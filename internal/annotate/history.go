package annotate

// History는 캡처 하나의 주석과 실행 취소·다시 실행 기록이다. 빈 값을 그대로 쓸 수 있다.
type History struct {
	shapes []Shape
	undo   []op
	redo   []op
}

// op은 실행 취소의 한 단계다. 도형 하나를 더한 동작이거나, 모든 주석을 한 번에 지운 동작이다.
type op struct {
	added   Shape
	clear   bool
	cleared []Shape // clear가 참일 때 지운 도형 전체(지우기 직전 순서)
}

// Shapes는 주석을 그린 순서로 돌려준다. 번호는 이 순서대로 1부터 붙는다. 돌려준 값은 고치지 않는다.
func (h *History) Shapes() []Shape { return h.shapes }

// Snapshot은 나중에 주석이 바뀌어도 그대로인 복사본을 돌려준다.
func (h *History) Snapshot() []Shape { return append([]Shape{}, h.shapes...) }

// Len은 주석 수다.
func (h *History) Len() int { return len(h.shapes) }

// CanUndo는 되돌릴 동작이 있는지 알려 준다.
func (h *History) CanUndo() bool { return len(h.undo) > 0 }

// CanRedo는 다시 실행할 취소된 동작이 있는지 알려 준다.
func (h *History) CanRedo() bool { return len(h.redo) > 0 }

// Add는 도형을 더하고 다시 실행 기록을 비운다.
func (h *History) Add(s Shape) {
	h.shapes = append(h.shapes, s)
	h.undo = append(h.undo, op{added: s})
	h.redo = nil
}

// Clear는 모든 주석을 되돌릴 수 있는 한 동작으로 지운다. 지울 것이 없으면 false다.
func (h *History) Clear() bool {
	if len(h.shapes) == 0 {
		return false
	}
	h.undo = append(h.undo, op{clear: true, cleared: h.shapes})
	h.shapes = nil
	h.redo = nil
	return true
}

// Undo는 마지막 동작을 되돌린다. 되돌릴 것이 없으면 false다.
func (h *History) Undo() bool {
	if len(h.undo) == 0 {
		return false
	}
	last := h.undo[len(h.undo)-1]
	h.undo = h.undo[:len(h.undo)-1]
	if last.clear {
		h.shapes = append([]Shape(nil), last.cleared...)
	} else {
		h.shapes = h.shapes[:len(h.shapes)-1]
	}
	h.redo = append(h.redo, last)
	return true
}

// Redo는 마지막으로 취소한 동작을 다시 적용한다. 다시 적용할 것이 없으면 false다.
func (h *History) Redo() bool {
	if len(h.redo) == 0 {
		return false
	}
	last := h.redo[len(h.redo)-1]
	h.redo = h.redo[:len(h.redo)-1]
	if last.clear {
		h.shapes = nil
	} else {
		h.shapes = append(h.shapes, last.added)
	}
	h.undo = append(h.undo, last)
	return true
}
