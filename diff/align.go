package diff

import "errors"

// ErrTooLarge indicates the comparison exceeds an alignment resource limit.
var ErrTooLarge = errors.New("diff alignment exceeds resource limit")

const (
	maxSteps          = 4000
	maxAlignmentCells = 1_000_000
	maxMessageCells   = 8_000_000
)

type matchWeight uint8

const (
	noMatch matchWeight = iota
	regularMatch
	preferredMatch
)

// pair represents a matched pair of indices in two sequences.
type pair struct{ left, right int }

// score represents the number of matches and preferred matches in an alignment.
type score struct{ matches, preferred int32 }

func (s score) better(other score) bool {
	return s.matches > other.matches || s.matches == other.matches && s.preferred > other.preferred
}

// align computes a weighted longest common subsequence.
// It maximizes matches, then preferred matches, then
// selects the lexicographically earliest index pairs.
func align(left, right int, budget *int, weight func(int, int) matchWeight) ([]pair, error) {
	if left == 0 || right == 0 {
		return nil, nil
	}
	if left+1 > maxAlignmentCells/(right+1) || left+1 > *budget/(right+1) {
		return nil, ErrTooLarge
	}
	width := right + 1
	cells := (left + 1) * width
	*budget -= cells
	table := make([]score, cells)
	paired := func(i, j int, w matchWeight) score {
		s := table[(i+1)*width+j+1]
		s.matches++
		if w == preferredMatch {
			s.preferred++
		}
		return s
	}
	for i := left - 1; i >= 0; i-- {
		for j := right - 1; j >= 0; j-- {
			index := i*width + j
			best := table[index+width]
			if skip := table[index+1]; skip.better(best) {
				best = skip
			}
			if w := weight(i, j); w != noMatch {
				if use := paired(i, j, w); use.better(best) {
					best = use
				}
			}
			table[index] = best
		}
	}
	pairs := make([]pair, 0, table[0].matches)
	startRight := 0
	target := table[0]
	for i := 0; i < left && target.matches > 0; i++ {
		for j := startRight; j < right; j++ {
			if w := weight(i, j); w != noMatch && paired(i, j, w) == target {
				pairs = append(pairs, pair{i, j})
				startRight, target = j+1, table[(i+1)*width+j+1]
				break
			}
		}
	}
	return pairs, nil
}
