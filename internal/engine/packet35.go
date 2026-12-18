package engine

// packetSpecContext returns the spec-derived parts of a task packet: global constraints,
// design-doc line ranges and the spec accept lines the task's criteria cover. It returns
// nothing until spec intake fills it in.
func (h *handle) packetSpecContext(t Task) (constraints, ranges, specLines []string) {
	return nil, nil, nil
}
