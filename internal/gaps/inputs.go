package gaps

import (
	"math/big"
	"math/rand/v2"
	"slices"
)

const (
	maxPool      = 24
	mixed        = maxPool + maxPool
	twice        = 2
	seed         = 1
	randomDraws  = 8
	maxListDraws = 12
	maxListLen   = 5
)

// pools holds the values that are tried for each type. The seed is fixed, so that the answer
// is the same every time.
type pools struct {
	random    *rand.Rand
	constants []*big.Int
}

func newPools(constants []*big.Int) *pools {
	return &pools{
		random:    rand.New(rand.NewPCG(seed, twice)), //nolint:gosec // the same each run
		constants: constants,
	}
}

// numbers are the edges of the type, small numbers, the written ones and a few drawn.
func (p *pools) numbers(typed *typ) []*big.Int {
	low, high := typed.width()
	one := big.NewInt(1)

	var out []*big.Int

	add := func(n *big.Int) {
		if typed.holds(n) &&
			!slices.ContainsFunc(out, func(have *big.Int) bool { return have.Cmp(n) == 0 }) {
			out = append(out, n)
		}
	}

	for _, small := range []int64{0, 1, 2, 3, 5, -1, -2, 7, 10} {
		add(big.NewInt(small))
	}

	for _, found := range p.constants {
		add(found)
		add(new(big.Int).Add(found, one))
		add(new(big.Int).Sub(found, one))
	}

	add(low)
	add(high)
	add(new(big.Int).Add(low, one))
	add(new(big.Int).Sub(high, one))

	span := new(big.Int).Sub(high, low).Uint64()

	for index := range randomDraws {
		drawn := p.random.Uint64()
		if index%2 == 0 {
			drawn %= 100
		} else if span < 1<<wordBits-1 {
			drawn %= span + 1
		}

		add(new(big.Int).Add(low, new(big.Int).SetUint64(drawn)))
	}

	return out
}

func (p *pools) values(typed *typ) []value {
	typed = typed.final()

	switch typed.kind {
	case kindBool:
		return []value{truth(false), truth(true)}
	case kindInt, kindNumber:
		var out []value

		for _, n := range p.numbers(typed) {
			out = append(out, number(n))
		}

		return out
	case kindOption:
		out := []value{group()}
		for _, one := range head(p.values(typed.elems[0]), maxPool) {
			out = append(out, group(one))
		}

		return out
	case kindTuple:
		return p.tuples(typed)
	case kindSlice:
		return p.lists(typed)
	case kindAny, kindUnit, kindNever:
		return []value{group()}
	default:
		return nil
	}
}

func head(all []value, n int) []value { return all[:min(len(all), n)] }

func (p *pools) pick(all []value) value { return all[p.random.IntN(len(all))] }

func (p *pools) tuples(of *typ) []value {
	parts := make([][]value, len(of.elems))
	for index := range parts {
		parts[index] = p.values(of.elems[index])
	}

	out := make([]value, 0, mixed)

	for turn := range mixed {
		items := make([]value, len(parts))
		for index := range parts {
			// The first few are each part's own, the rest are mixed.
			if turn < maxPool/3 {
				items[index] = parts[index][min(turn, len(parts[index])-1)]
			} else {
				items[index] = p.pick(parts[index])
			}
		}

		out = append(out, group(items...))
	}

	return out
}

func (p *pools) lists(of *typ) []value {
	inside := p.values(of.elems[0])
	out := make([]value, 0, maxPool)
	out = append(out, group())

	for _, one := range head(inside, 4) { //nolint:mnd // a few lists of one
		out = append(out, group(one), group(one, one))
	}

	out = append(out, group(head(inside, 3)...)) //nolint:mnd // one list in order

	for range maxListDraws {
		items := make([]value, 1+p.random.IntN(maxListLen))
		for index := range items {
			items[index] = p.pick(head(inside, maxListLen*2)) //nolint:mnd // small ones
		}

		out = append(out, group(items...))
	}

	return out
}

const (
	maxTries  = 3000
	maxUsed   = 200
	smallOnes = 8
)

// rows are the inputs tried so far.
type rows struct {
	use  func([]value) (taken, stop bool)
	seen map[string]bool
	all  [][]value
	used int
}

// try tries the inputs at these places in the pools, once, and says whether that was the end.
func (r *rows) try(places []int) bool {
	key := make([]byte, len(places))
	row := make([]value, len(places))

	for index, place := range places {
		key[index] = byte(place) //nolint:gosec // a pool is shorter than a byte counts
		row[index] = r.all[index][place]
	}

	if r.seen[string(key)] {
		return false
	}

	r.seen[string(key)] = true

	taken, stop := r.use(row)
	if taken {
		r.used++
	}

	return stop || r.used >= maxUsed
}

// every tries each combination, where there are few.
func (r *rows) every(total int) {
	places := make([]int, len(r.all))

	for range total {
		if r.try(places) {
			return
		}

		for index := range places {
			places[index]++
			if places[index] < len(r.all[index]) {
				break
			}

			places[index] = 0
		}
	}
}

// draw tries the first of every pool together, and then mixtures, mostly of small values.
func (r *rows) draw(random *rand.Rand) {
	places := make([]int, len(r.all))

	for turn := range maxTries {
		for index := range places {
			switch {
			case turn < maxPool:
				places[index] = turn % len(r.all[index])
			case turn%2 == 0:
				places[index] = random.IntN(min(len(r.all[index]), smallOnes))
			default:
				places[index] = random.IntN(len(r.all[index]))
			}
		}

		if r.try(places) {
			return
		}
	}
}

// rows gives the inputs to try, the edges and small values first. use says whether one was
// taken, and rows ends once enough are.
func (p *pools) rows(params []*typ, use func([]value) (taken, stop bool)) {
	out := &rows{use: use, seen: map[string]bool{}, all: make([][]value, len(params)), used: 0}
	total := 1

	for index := range params {
		out.all[index] = p.values(params[index])
		total = min(total*len(out.all[index]), maxTries+1)
	}

	if total <= maxUsed {
		out.every(total)
	} else {
		out.draw(p.random)
	}
}

// others are results that the code did not give, each once.
type others struct {
	all   []value
	given value
}

func (o *others) add(found value) {
	if !found.equal(o.given) && !slices.ContainsFunc(o.all, found.equal) {
		o.all = append(o.all, found)
	}
}

// answers are the other results that are held against the contract.
func (p *pools) answers(typed *typ, given value, near []*big.Int) []value {
	typed = typed.final()
	out := &others{given: given, all: nil}

	switch typed.kind {
	case kindBool:
		out.add(truth(!given.truth))
	case kindInt, kindNumber:
		for _, one := range p.near(typed, given.n, near) {
			out.add(number(one))
		}
	case kindOption:
		p.optionAnswers(out, typed, near)
	case kindTuple:
		p.tupleAnswers(out, typed, near)
	case kindAny, kindUnit, kindNever, kindSlice:
	default:
		giveUp()
	}

	return out.all
}

func (p *pools) optionAnswers(out *others, typed *typ, near []*big.Int) {
	out.add(group())

	inside := number(new(big.Int))
	if len(out.given.items) == 1 {
		inside = out.given.items[0]
	} else if found := p.values(typed.elems[0]); len(found) > 0 {
		inside = found[0]
		out.add(group(inside))
	}

	for _, one := range p.answers(typed.elems[0], inside, near) {
		out.add(group(one))
	}
}

func (p *pools) tupleAnswers(out *others, typed *typ, near []*big.Int) {
	for index := range typed.elems {
		for _, one := range head(p.answers(typed.elems[index], out.given.items[index], near), maxPool/twice) {
			items := slices.Clone(out.given.items)
			items[index] = one
			out.add(group(items...))
		}
	}

	swapped := slices.Clone(out.given.items)
	if len(swapped) == twice && typed.elems[0].kind == typed.elems[1].kind {
		swapped[0], swapped[1] = swapped[1], swapped[0]
		out.add(group(swapped...))
	}
}

// near are the numbers that a wrong function could well give.
func (p *pools) near(typed *typ, given *big.Int, near []*big.Int) []*big.Int {
	low, high := typed.width()
	one, two := big.NewInt(1), big.NewInt(twice)
	all := []*big.Int{
		new(big.Int), one, two,
		new(big.Int).Add(given, one), new(big.Int).Sub(given, one),
		new(big.Int).Add(given, two), new(big.Int).Sub(given, two),
		new(big.Int).Mul(given, two), new(big.Int).Quo(given, two),
		low, high, new(big.Int).Sub(high, one),
	}

	for _, found := range near[:min(len(near), randomDraws)] {
		all = append(all, found, new(big.Int).Add(found, one), new(big.Int).Sub(found, one))
	}

	if len(near) > 1 {
		all = append(all, new(big.Int).Add(near[0], near[1]), new(big.Int).Sub(near[0], near[1]))
	}

	all = append(all, p.constants[:min(len(p.constants), randomDraws)]...)
	all = append(all, new(big.Int).SetUint64(p.random.Uint64N(1000))) //nolint:mnd // one drawn

	return slices.DeleteFunc(all, func(n *big.Int) bool { return !typed.holds(n) })
}

// numbersIn are all numbers that a value holds.
func numbersIn(v value, into []*big.Int) []*big.Int {
	if v.n != nil {
		return append(into, v.n)
	}

	for _, one := range v.items {
		into = numbersIn(one, into)
	}

	return into
}
