package resolver

import (
	"testing"

	"github.com/apito-io/types/protobuff"
	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/structpb"
)

func failedWith(t *testing.T, m map[string]interface{}) *protobuff.ExecuteResponse {
	t.Helper()
	st, err := structpb.NewStruct(m)
	if err != nil {
		t.Fatal(err)
	}
	a, err := anypb.New(st)
	if err != nil {
		t.Fatal(err)
	}
	return &protobuff.ExecuteResponse{Success: false, Message: "Execution failed: HTTP 400: zone is taken", Result: a}
}

func TestCodedErrorFromFailedResponse(t *testing.T) {
	got := codedErrorFromFailedResponse(failedWith(t, map[string]interface{}{"error": "zone is taken", "code": float64(400)}))
	if got == nil || got.Code != 400 || got.Message != "zone is taken" {
		t.Fatalf("got %+v", got)
	}
	if codedErrorFromFailedResponse(failedWith(t, map[string]interface{}{"error": "x", "code": float64(200)})) != nil {
		t.Fatal("a success code is not an error status")
	}
	if codedErrorFromFailedResponse(&protobuff.ExecuteResponse{Success: false, Message: "boom"}) != nil {
		t.Fatal("older plugins (no result) keep the 500 path")
	}
	ok := failedWith(t, map[string]interface{}{"error": "x", "code": float64(400)})
	ok.Success = true
	if codedErrorFromFailedResponse(ok) != nil {
		t.Fatal("successful responses are not errors")
	}
}
