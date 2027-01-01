package ows

import "go.temporal.io/sdk/workflow"

// Only one active top-level listen.to.one, type equality and default data
// projection. The rollover signal is a host control outside the DSL.
type checkpoint struct {
	Index  int
	Trace  result
	Events []object
}

func (m *machine) listen(task object, buffer []object) (any, string, object) {
	kind, ok := field(task, "listen.to.one.with.type")
	if !ok {
		return nil, "", fault("configuration", 400, "expected one event type")
	}
	m.waiting = true
	defer func() { m.waiting = false }()
	events := workflow.GetSignalChannel(m.ctx, "event")
	roll := workflow.GetSignalChannel(m.ctx, "roll")
	for {
		var event object
		if len(buffer) > 0 {
			event, buffer = buffer[0], buffer[1:]
		} else {
			if err := workflow.Await(m.ctx, func() bool { return events.Len() > 0 || roll.Len() > 0 }); err != nil {
				return nil, "", fault("runtime", 500, err.Error())
			}
			var policy string
			if roll.ReceiveAsync(&policy) {
				m.pending = &checkpoint{}
				if policy == "carry" {
					for events.ReceiveAsync(&event) {
						m.pending.Events = append(m.pending.Events, event)
						event = nil
					}
				}
				return nil, "", nil
			}
			events.Receive(m.ctx, &event)
		}
		if event["type"] == kind {
			next, _ := task["then"].(string)
			value, err := m.transform(task, "output.as", []any{event["data"]}, object{"input": m.Visits[len(m.Visits)-1].Bound})
			return value, next, err
		}
	}
}
