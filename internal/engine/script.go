package engine

import (
	"encoding/json"
	"fmt"
	starjson "go.starlark.net/lib/json"
	"go.starlark.net/starlark"
)

// Script runs a bounded transform with no imports or host capabilities.
func Script(n Node, v Value) (Value, error) {
	thread := &starlark.Thread{Name: n.ID, Print: func(*starlark.Thread, string) {}}
	thread.SetMaxExecutionSteps(50000)
	globals, err := starlark.ExecFile(thread, n.ID, n.Code, nil)
	if err != nil {
		return v, err
	}
	run, ok := globals["run"].(starlark.Callable)
	if !ok {
		return v, fmt.Errorf("script must define run(tag, data)")
	}
	data, err := json.Marshal(v.Data)
	if err != nil {
		return v, err
	}
	input, err := starlark.Call(thread, starjson.Module.Members["decode"], starlark.Tuple{starlark.String(data)}, nil)
	if err != nil {
		return v, err
	}
	result, err := starlark.Call(thread, run, starlark.Tuple{starlark.String(v.Tag), input}, nil)
	if err != nil {
		return v, err
	}
	encoded, err := starlark.Call(thread, starjson.Module.Members["encode"], starlark.Tuple{result}, nil)
	if err != nil {
		return v, err
	}
	out := Value{Tag: n.Returns}
	err = json.Unmarshal([]byte(encoded.(starlark.String)), &out.Data)
	return out, err
}
