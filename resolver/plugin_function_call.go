package resolver

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/apito-io/types/protobuff"
	"google.golang.org/protobuf/types/known/structpb"

	pluginService "github.com/apito-io/engine/services/plugin"
)

// CallPluginFunction calls a running plugin's function handler and returns the object it
// answered with. It waits at most timeout. A plugin that is not running, fails, or answers
// with something other than an object is an error. The host uses it for checks that must
// answer before a write (billing checks); it never retries.
func (s *GraphQLServer) CallPluginFunction(ctx context.Context, pluginID, handler string, args map[string]interface{}, timeout time.Duration) (map[string]interface{}, error) {
	if s == nil {
		return nil, errors.New("plugin host is not configured")
	}
	if ctx == nil {
		ctx = context.Background()
	}
	plugin := s.tryGetPluginNoBlock(pluginID)
	if plugin == nil || plugin.Client == nil || plugin.PluginConfigurations == nil {
		return nil, fmt.Errorf("plugin %s is not running", pluginID)
	}
	rpcClient, err := plugin.Client.Client()
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", pluginID, err)
	}
	raw, err := rpcClient.Dispense(plugin.PluginConfigurations.ExportedVariable)
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", pluginID, err)
	}
	loaded, ok := raw.(*pluginService.HashiCorpNormalPluginGRPC)
	if !ok {
		return nil, fmt.Errorf("plugin %s is not a valid plugin", pluginID)
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	projectID, _ := args["project_id"].(string)
	if check, ok := args["check"].(map[string]interface{}); ok && projectID == "" {
		projectID, _ = check["project_id"].(string)
	}
	resp, err := loaded.Execute(cctx, handler, "function", args, s.pluginExecuteContext(cctx, pluginID, projectID))
	if err != nil {
		return nil, fmt.Errorf("plugin %s: %w", pluginID, err)
	}
	return pluginFunctionObject(pluginID, resp)
}

// pluginFunctionObject reads a function's answer. The Go plugin SDK sends either a struct
// {"data": result, ...} or, for results with lists of objects, a string value holding that
// struct as JSON ("serialization": "json_bytes").
func pluginFunctionObject(pluginID string, resp *protobuff.ExecuteResponse) (map[string]interface{}, error) {
	if resp == nil {
		return nil, fmt.Errorf("plugin %s gave no answer", pluginID)
	}
	if !resp.Success {
		if coded := codedErrorFromFailedResponse(resp); coded != nil {
			return nil, coded
		}
		msg := strings.TrimSpace(resp.Message)
		if msg == "" {
			msg = "plugin reported a failure"
		}
		return nil, fmt.Errorf("plugin %s: %s", pluginID, msg)
	}
	if resp.Result == nil {
		return nil, fmt.Errorf("plugin %s answered without a result", pluginID)
	}
	var envelope map[string]interface{}
	var st structpb.Struct
	if err := resp.Result.UnmarshalTo(&st); err == nil {
		envelope = st.AsMap()
	} else {
		var v structpb.Value
		if err := resp.Result.UnmarshalTo(&v); err != nil {
			return nil, fmt.Errorf("plugin %s answered in an unknown format", pluginID)
		}
		s, ok := v.AsInterface().(string)
		if !ok || json.Unmarshal([]byte(s), &envelope) != nil {
			return nil, fmt.Errorf("plugin %s answered in an unknown format", pluginID)
		}
	}
	data, ok := envelope["data"].(map[string]interface{})
	if !ok {
		return nil, fmt.Errorf("plugin %s did not answer with an object", pluginID)
	}
	return data, nil
}
