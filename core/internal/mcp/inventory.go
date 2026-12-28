package mcp

import (
	"context"
	"encoding/json"
	"io"
)

type InventoryCall func(context.Context, string, string, json.RawMessage) (json.RawMessage, error)

func ServeInventory(ctx context.Context, in io.ReadCloser, out io.Writer, version string, call InventoryCall) error {
	list := object{"tools": []object{
		{"name": "hosts_list", "description": "List saved hosts. Set ping to refresh status.", "inputSchema": object{"type": "object", "properties": object{"ping": object{"type": "boolean"}}, "additionalProperties": false}},
		{"name": "host_status", "description": "Read the status of one saved host or local.", "inputSchema": object{"type": "object", "properties": object{"host": object{"type": "string"}}, "additionalProperties": false}},
	}}
	return serve(ctx, in, out, version, nil, list, call)
}
func (s *server) inventoryResult(ctx context.Context, name string, args object) object {
	invalid := object{"isError": true, "content": []object{{"type": "text", "text": "ERR_INVALID_PARAMS"}}}
	if name == "hosts_list" {
		if _, ok := args["ping"].(bool); len(args) != 0 && (!ok || len(args) != 1) {
			return invalid
		}
	} else if name == "host_status" {
		if _, ok := args["host"].(string); len(args) != 0 && (!ok || len(args) != 1) {
			return invalid
		}
	} else {
		return invalid
	}
	data, err := json.Marshal(args)
	if err != nil {
		return invalid
	}
	reply, err := s.inventory(ctx, "mcp", name, data)
	if err != nil {
		return object{"isError": true, "content": []object{{"type": "text", "text": err.Error()}}}
	}
	return object{"isError": false, "content": []object{{"type": "text", "text": string(reply)}}}
}
