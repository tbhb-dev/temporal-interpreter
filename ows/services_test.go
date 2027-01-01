package ows

import (
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"go.temporal.io/sdk/workflow"
)

type call struct {
	Kind, Path, ID, Time string
	Args                 object
	Input                any
}
type response struct {
	Value any
	Fault object
}

func (m *machine) effect(task object, input any, vars object, path string) (any, object) {
	kind, _ := task["call"].(string)
	spec := task["with"]
	if task["emit"] != nil {
		kind = "emit"
		spec, _ = field(task, "emit.event.with")
	}
	args, err := m.eval(spec, input, vars, false)
	if err != nil {
		return nil, err
	}
	c := call{kind, path, fmt.Sprintf("%s:%s:%d", workflow.GetInfo(m.ctx).WorkflowExecution.RunID, path, len(m.Visits)), workflow.Now(m.ctx).UTC().Format(time.RFC3339Nano), args.(object), input}
	var r response
	if e := workflow.ExecuteActivity(m.ctx, service, c).Get(m.ctx, &r); e != nil {
		return nil, fault("runtime", 500, e.Error())
	}
	return r.Value, r.Fault
}

var slot = regexp.MustCompile(`\{([a-zA-Z]+)\}`)

// No HTTP client or credential store. The URL identifies a local fixture.
// These are the two operations in the pinned Petstore example.
func service(c call) (response, error) {
	a := c.Args
	if c.Kind == "emit" {
		a["specversion"], a["id"], a["time"] = "1.0", c.ID, c.Time
		return response{Value: a}, nil
	}
	var uri string
	switch c.Kind {
	case "http":
		if a["method"] != "get" {
			return response{}, fmt.Errorf("fixture expects get")
		}
		endpoint, _ := field(a, "endpoint.uri")
		uri = slot.ReplaceAllStringFunc(endpoint.(string), func(s string) string {
			v, _ := field(c.Input, s[1:len(s)-1])
			return url.PathEscape(fmt.Sprint(v))
		})
	case "openapi":
		endpoint, _ := field(a, "document.endpoint")
		if endpoint != "https://petstore.swagger.io/v2/swagger.json" {
			return response{}, fmt.Errorf("unknown fixture")
		}
		params := a["parameters"].(object)
		switch a["operationId"] {
		case "findPetsByStatus":
			uri = fmt.Sprint("https://petstore.swagger.io/v2/pet/findByStatus?status=", params["status"])
		case "getPetById":
			uri = fmt.Sprint("https://petstore.swagger.io/v2/pet/", params["petId"])
		}
	}
	pet := func(id int) object { return object{"id": id, "name": "Milou", "status": "available"} }
	var content any
	switch {
	case strings.HasPrefix(uri, "https://httpbin.org/basic-auth/"):
		user, _ := field(a, "endpoint.authentication.basic.username")
		pass, _ := field(a, "endpoint.authentication.basic.password")
		if uri != fmt.Sprintf("https://httpbin.org/basic-auth/%s/%s", user, pass) {
			return response{}, fmt.Errorf("fixture parameters differ")
		}
		content = object{"authenticated": true}
	case uri == "https://petstore.swagger.io/v2/pet/findByStatus?status=available":
		content = []any{pet(1)}
	case strings.HasPrefix(uri, "https://petstore.swagger.io/v2/pet/getPetByName/"):
		return response{Fault: fault("communication", 404, http.StatusText(404))}, nil
	case strings.HasPrefix(uri, "https://petstore.swagger.io/v2/pet/"):
		id, err := strconv.Atoi(strings.TrimPrefix(uri, "https://petstore.swagger.io/v2/pet/"))
		if err != nil {
			return response{}, err
		}
		content = pet(id)
	default:
		return response{}, fmt.Errorf("unknown local service")
	}
	if a["output"] == "response" {
		content = object{"request": object{"method": "GET", "uri": uri, "headers": object{}}, "headers": object{"Content-Type": "application/json"}, "statusCode": 200, "content": content}
	}
	return response{Value: content}, nil
}
