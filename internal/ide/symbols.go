package ide

import (
	"strings"
	"unicode/utf8"
)

// Symbol is a proof symbol, its name and what is typed to get it.
type Symbol struct {
	Text  string `json:"symbol"`
	Name  string `json:"name"`
	Input string `json:"input"`
}

// One line for each: the symbol, what is typed after the backslash, and the name.
//
//nolint:dupword // the names of the symbols repeat words
const symbolTable = `≡ equiv identical to
≢ nequiv not identical to
≠ ne not equal to
≤ le less-than or equal to
≥ ge greater-than or equal to
→ to rightwards arrow
← gets leftwards arrow
↔ iff left right arrow
↦ mapsto rightwards arrow from bar
⇒ Rightarrow rightwards double arrow
∀ forall for all
∃ exists there exists
λ lambda greek small letter lamda
∧ and logical and
∨ or logical or
¬ not not sign
⊤ top down tack
⊥ bot up tack
⊢ vdash right tack
∈ in element of
∉ notin not an element of
⊆ subseteq subset of or equal to
⊂ subset subset of
∪ cup union
∩ cap intersection
⊎ uplus multiset union
∅ empty empty set
∘ comp ring operator
× times multiplication sign
÷ div division sign
· cdot middle dot
± pm plus-minus sign
∷ cons proportion
ℕ N double-struck capital n
ℤ Z double-struck capital z
ℚ Q double-struck capital q
ℝ R double-struck capital r
𝓁 ell mathematical script small l
◌ hole dotted circle
• bullet bullet
⟨ langle mathematical left angle bracket
⟩ rangle mathematical right angle bracket
⟦ [[ mathematical left white square bracket
⟧ ]] mathematical right white square bracket
⦃ {{ left white curly bracket
⦄ }} right white curly bracket
α alpha greek small letter alpha
β beta greek small letter beta
γ gamma greek small letter gamma
δ delta greek small letter delta
ε epsilon greek small letter epsilon
θ theta greek small letter theta
μ mu greek small letter mu
π pi greek small letter pi
σ sigma greek small letter sigma
τ tau greek small letter tau
φ phi greek small letter phi
ψ psi greek small letter psi
ω omega greek small letter omega
Γ Gamma greek capital letter gamma
Δ Delta greek capital letter delta
Σ Sigma greek capital letter sigma
Π Pi greek capital letter pi
₀ _0 subscript zero
₁ _1 subscript one
₂ _2 subscript two
₃ _3 subscript three`

// ProofSymbols lists every symbol that can be typed by name.
func ProofSymbols() []Symbol {
	var out []Symbol

	for line := range strings.SplitSeq(symbolTable, "\n") {
		text, rest, _ := strings.Cut(line, " ")
		typed, name, _ := strings.Cut(rest, " ")
		out = append(out, Symbol{Text: text, Name: name, Input: `\` + typed})
	}

	return out
}

// SymbolTyped is the symbol that the text, such as \to, stands for.
func SymbolTyped(typed string) (Symbol, bool) {
	for _, one := range ProofSymbols() {
		if one.Input == typed {
			return one, true
		}
	}

	return Symbol{}, false //nolint:exhaustruct_v5 // no symbol
}

// SymbolAt is the symbol that covers the byte at the offset.
func SymbolAt(text string, offset int) (Symbol, Span, bool) {
	if offset < 0 || offset >= len(text) {
		return Symbol{}, Span{Start: 0, End: 0}, false //nolint:exhaustruct_v5 // no symbol
	}

	for offset > 0 && !utf8.RuneStart(text[offset]) {
		offset--
	}

	_, size := utf8.DecodeRuneInString(text[offset:])

	for _, one := range ProofSymbols() {
		if one.Text == text[offset:offset+size] {
			return one, Span{Start: offset, End: offset + size}, true
		}
	}

	return Symbol{}, Span{Start: 0, End: 0}, false //nolint:exhaustruct_v5 // no symbol
}
