package resolver

import (
	"encoding/json"
	"testing"

	"github.com/apito-io/types/protobuff"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"
)

func TestPluginFunctionObject(t *testing.T) {
	st, _ := structpb.NewStruct(map[string]interface{}{"data": map[string]interface{}{"decision": "allow"}, "function_name": "check"})
	a, _ := anypb.New(st)
	got, err := pluginFunctionObject("p", &protobuff.ExecuteResponse{Success: true, Result: a})
	if err != nil || got["decision"] != "allow" {
		t.Fatalf("struct answer = %v, %v", got, err)
	}

	raw, _ := json.Marshal(map[string]interface{}{"data": map[string]interface{}{"decision": "deny", "rows": []interface{}{map[string]interface{}{"a": 1}}}, "serialization": "json_bytes"})
	v, _ := anypb.New(structpb.NewStringValue(string(raw)))
	got, err = pluginFunctionObject("p", &protobuff.ExecuteResponse{Success: true, Result: v})
	if err != nil || got["decision"] != "deny" {
		t.Fatalf("json_bytes answer = %v, %v", got, err)
	}

	if _, err := pluginFunctionObject("p", &protobuff.ExecuteResponse{Success: false, Message: "boom"}); err == nil {
		t.Fatal("a failed call is an error")
	}
	list, _ := structpb.NewStruct(map[string]interface{}{"data": []interface{}{"x"}})
	l, _ := anypb.New(list)
	if _, err := pluginFunctionObject("p", &protobuff.ExecuteResponse{Success: true, Result: l}); err == nil {
		t.Fatal("a non-object answer is an error")
	}
	if _, err := pluginFunctionObject("p", nil); err == nil {
		t.Fatal("no answer is an error")
	}
}
