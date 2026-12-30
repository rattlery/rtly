package lsp

import (
	"context"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/rattlery/rtly/internal/ide"
)

// The token types, in the order of tokenTypes.
const (
	tokenNamespace = iota
	tokenType
	tokenStruct
	tokenEnum
	tokenEnumMember
	tokenInterface
	tokenParameter
	tokenVariable
	tokenProperty
	tokenFunction
	tokenMethod
	tokenMacro
)

// The token modifiers, as bits in the order of tokenModifiers.
type modifiers int

const (
	modDeclaration modifiers = 1 << iota
	modReadonly
	modGhost
	modProof
	modHole
)

func tokenTypes() []string {
	return []string{
		"namespace", "type", "struct", "enum", "enumMember", "interface", "parameter", "variable",
		"property", "function", "method", "macro",
	}
}

func tokenModifiers() []string {
	return []string{"declaration", "readonly", wordGhost, "proof", "hole"}
}

type semanticTokens struct {
	Data []int `json:"data"`
}

type colouring struct {
	doc *shaped
	// known is the kind of each name that the file declares or imports.
	known     map[string]ide.Kind
	clause    map[int]bool
	attribute map[int]bool
	params    []parameters
}

type parameters struct {
	names []string
	whole ide.Span
}

func (s *Server) semanticTokens(_ context.Context, doc *shaped, _ *shapeParams) any {
	paint := colouring{
		doc:       doc,
		known:     map[string]ide.Kind{},
		params:    nil,
		clause:    map[int]bool{},
		attribute: map[int]bool{},
	}

	visible := s.project(doc.doc.Path).
		Now().
		Visible(doc.file.Path, 0)
	for index := range visible {
		paint.known[visible[index].Item.Name] = visible[index].Item.Kind
	}

	for index := range doc.file.Items {
		item := &doc.file.Items[index]
		for _, clause := range item.Clauses {
			paint.clause[clause.At.Start] = true
		}

		if item.Kind == ide.Func {
			names, _ := parametersOf(item.Signature)
			paint.params = append(paint.params, parameters{names: names, whole: item.Whole})
		}
	}

	paint.attributes()

	out := []int{}
	before := Position{Line: 0, Character: 0}

	for _, token := range doc.file.Tokens() {
		// The word that opens a clause is a keyword, which the grammar colours.
		if paint.clause[token.At.Start] || paint.leftToGrammar(&token) {
			continue
		}

		kind, mods := paint.paint(&token)
		start := doc.position(token.At.Start)
		character := start.Character

		if start.Line == before.Line {
			character -= before.Character
		}

		out = append(out, start.Line-before.Line, character,
			doc.position(token.At.End).Character-start.Character, kind, int(mods))
		before = start
	}

	return semanticTokens{Data: out}
}

// attributes marks every word of an attribute, which the grammar colours.
func (c *colouring) attributes() {
	for place := range c.doc.lexemes {
		open := place + 1
		if c.doc.sign(open) == "!" {
			open++
		}

		closed, ok := c.doc.match[open]
		if c.doc.sign(place) == "#" && c.doc.sign(open) == "[" && ok {
			for one := open; one < closed; one++ {
				c.attribute[c.doc.lexemes[one].At.Start] = true
			}
		}
	}
}

func (c *colouring) leftToGrammar(token *ide.Token) bool {
	if c.attribute[token.At.Start] {
		return true
	}

	if c.doc.file.Lang != ide.AnTT {
		return false
	}

	switch c.doc.text(token.At) {
	case "from", "use", "mod", "where", "abbrev", "pub", "ruleset", "record":
		return true
	default:
		return false
	}
}

func (c *colouring) paint(token *ide.Token) (int, modifiers) {
	name := c.doc.text(token.At)
	place := c.doc.lexemeAt(token.At.Start)
	before := c.doc.sign(place - 1)
	mods := marks(token)

	if kind, ok := c.special(name, place); ok {
		return kind, mods
	}

	kind := c.kindOf(token, name, before)
	if kind == ide.Func && (before == "." || token.Declares && c.isMethod(token.At.Start)) {
		return tokenMethod, mods
	}

	return tokenOf(kind), mods | marksOf(kind)
}

// marksOf is the modifiers that follow from what a name is.
func marksOf(kind ide.Kind) modifiers {
	if kind == ide.Const {
		return modReadonly
	}

	if kind == ide.Lemma || kind == ide.Proof || kind == ide.Spec {
		return modProof
	}

	return 0
}

// marks is the modifiers that the reader of the source already knows.
func marks(token *ide.Token) modifiers {
	var out modifiers

	for bit, on := range map[modifiers]bool{
		modDeclaration: token.Declares, modGhost: token.Ghost,
		modProof: token.Proof, modHole: token.Hole,
	} {
		if on {
			out |= bit
		}
	}

	return out
}

// special is the type of a name that its place tells more about than its declaration does.
func (c *colouring) special(name string, place int) (int, bool) {
	before := c.doc.sign(place - 1)

	switch {
	case variant(name):
		return tokenEnumMember, true
	case before != "." && before != "::" && c.isParameter(name, c.doc.lexemes[place].At.Start):
		return tokenParameter, true
	case builtin(name):
		return tokenType, true
	case before == "::" && c.known[c.doc.word(place-pathStep)] == ide.Enum:
		return tokenEnumMember, true
	default:
		return 0, false
	}
}

// variant tells a variant of the prelude, which no source declares.
func variant(name string) bool {
	switch name {
	case "Some", "None", "Ok", "Err":
		return true
	default:
		return false
	}
}

func (c *colouring) kindOf(token *ide.Token, name, before string) ide.Kind {
	kind := token.Kind
	if known, ok := c.known[name]; ok && !token.Declares && before != "." && before != "::" {
		kind = known
	}

	if first, _ := utf8.DecodeRuneInString(name); kind == ide.Module && unicode.IsUpper(first) {
		return ide.Alias
	}

	return kind
}

func tokenOf(kind ide.Kind) int {
	kinds := map[ide.Kind]int{
		ide.Func: tokenFunction, ide.Spec: tokenFunction, ide.Lemma: tokenFunction,
		ide.Proof: tokenFunction, ide.Struct: tokenStruct, ide.Enum: tokenEnum,
		ide.Variant: tokenEnumMember, ide.Field: tokenProperty, ide.Trait: tokenInterface,
		ide.Impl: tokenType, ide.Alias: tokenType, ide.Module: tokenNamespace,
		ide.Macro: tokenMacro, ide.Param: tokenParameter,
	}
	if out, ok := kinds[kind]; ok {
		return out
	}

	return tokenVariable
}

func (c *colouring) isParameter(name string, offset int) bool {
	return slices.ContainsFunc(c.params, func(one parameters) bool {
		return one.whole.Start <= offset && offset < one.whole.End &&
			slices.Contains(one.names, name)
	})
}

func (c *colouring) isMethod(offset int) bool {
	return slices.ContainsFunc(c.doc.file.Items, func(item ide.Item) bool {
		return item.At.Start == offset && item.Container != ""
	})
}

func builtin(name string) bool {
	switch name {
	case "bool", "char", "str", "u8", "u16", "u32", "u64", "u128", "usize",
		"i8", "i16", "i32", "i64", "i128", "isize", "f32", "f64":
		return true
	default:
		return false
	}
}
