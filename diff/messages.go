package diff

import "fmt"

type messageEdit struct {
	kind        Classification
	key         pairKey
	path        string
	left, right map[string]value
}

type pairKey struct {
	left, right string
}

func messageEdits(left, right []message, leftStart, rightStart int, budget *int, previous map[pairKey]int) ([]messageEdit, error) {
	// A common prefix is always part of the earliest maximum message alignment.
	for leftStart < len(left) && rightStart < len(right) && left[leftStart].key == right[rightStart].key {
		leftStart++
		rightStart++
	}
	pairs, err := align(len(left)-leftStart, len(right)-rightStart, budget, func(i, j int) matchWeight {
		if left[leftStart+i].key == right[rightStart+j].key {
			return regularMatch
		}
		return noMatch
	})
	if err != nil {
		return nil, fmt.Errorf("model messages: %w", err)
	}
	var edits []messageEdit
	i, j := leftStart, rightStart
	emitEdits := func(endLeft, endRight int) {
		for i < endLeft && j < endRight {
			edits = append(edits, messageEdit{Modified, pairKey{left[i].key, right[j].key}, fmt.Sprintf("messages[%d]", i), left[i].fields, right[j].fields})
			i++
			j++
		}
		for ; i < endLeft; i++ {
			edits = append(edits, messageEdit{kind: Removed, key: pairKey{left: left[i].key}, path: fmt.Sprintf("messages[%d]", i)})
		}
		for ; j < endRight; j++ {
			edits = append(edits, messageEdit{kind: Added, key: pairKey{right: right[j].key}, path: fmt.Sprintf("messages[%d]", j)})
		}
	}
	emitGap := func(endLeft, endRight int) error {
		if len(previous) != 0 {
			// Keep earlier replacements aligned across index shifts within unequal gaps.
			startLeft, startRight := i, j
			known, err := align(endLeft-i, endRight-j, budget, func(a, b int) matchWeight {
				if previous[pairKey{left[startLeft+a].key, right[startRight+b].key}] > 0 {
					return regularMatch
				}
				return noMatch
			})
			if err != nil {
				return err
			}
			for _, p := range known {
				a, b := startLeft+p.left, startRight+p.right
				emitEdits(a, b)
				emitEdits(a+1, b+1)
			}
		}
		emitEdits(endLeft, endRight)
		return nil
	}
	for _, p := range pairs {
		if err := emitGap(leftStart+p.left, rightStart+p.right); err != nil {
			return nil, fmt.Errorf("model message history: %w", err)
		}
		i++
		j++
	}
	if err := emitGap(len(left), len(right)); err != nil {
		return nil, fmt.Errorf("model message history: %w", err)
	}
	return edits, nil
}

func (e messageEdit) changes(dst []FieldChange, prefix string) []FieldChange {
	path := prefix + e.path
	switch e.kind {
	case Modified:
		return compareFields(dst, path+".", e.left, e.right, nil)
	case Added:
		return append(dst, FieldChange{path, "unset", "message"})
	default:
		return append(dst, FieldChange{path, "message", "unset"})
	}
}

type messageHistory struct {
	budget      int
	left, right *request
	observed    map[pairKey]int
}

func (h *messageHistory) initial(dst []FieldChange, left, right *request) ([]FieldChange, error) {
	h.budget, h.observed = maxMessageCells, make(map[pairKey]int)
	if left == nil || right == nil {
		return dst, nil
	}
	edits, err := messageEdits(left.messages, right.messages, 0, 0, &h.budget, nil)
	if err != nil {
		return nil, err
	}
	for _, e := range edits {
		dst = e.changes(dst, "model_input.")
		h.observed[e.key]++
	}
	h.left, h.right = left, right
	return dst, nil
}

func (h *messageHistory) compare(dst []FieldChange, left, right *request) ([]FieldChange, error) {
	if left.before == nil && right.before == nil {
		return dst, nil
	}
	appendOnly := left.before != nil && left.before == h.left && right.before != nil && right.before == h.right &&
		left.appendFrom >= 0 && right.appendFrom >= 0
	startLeft, startRight := 0, 0
	previous := h.observed
	if appendOnly {
		startLeft, startRight = left.appendFrom, right.appendFrom
		previous = nil
	}
	edits, err := messageEdits(left.messages, right.messages, startLeft, startRight, &h.budget, previous)
	if err != nil {
		return nil, err
	}
	h.left, h.right = left, right
	if appendOnly {
		for _, e := range edits {
			dst = e.changes(dst, "model_input.")
			h.observed[e.key]++
		}
		return dst, nil
	}
	current := make(map[pairKey]int)
	for _, e := range edits {
		current[e.key]++
		if current[e.key] > h.observed[e.key] {
			dst = e.changes(dst, "model_input.")
		}
	}
	h.observed = current
	return dst, nil
}
