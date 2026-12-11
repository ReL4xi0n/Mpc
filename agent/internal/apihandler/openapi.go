package apihandler

import (
	"encoding/json"
	"strings"

	"mpc/internal/registry"
)

// firstSentence returns the first sentence of s, capped at 300 runes.
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	out := s
	for i, r := range s {
		if r == '\n' {
			out = s[:i]
			break
		}
		if r == '.' && (i+1 == len(s) || s[i+1] == ' ' || s[i+1] == '\n') {
			out = s[:i+1]
			break
		}
	}
	if rs := []rune(out); len(rs) > 300 {
		out = string(rs[:300])
	}
	return out
}

func buildOpenAPI(tools []registry.ToolSpec, base string) map[string]any {
	paths := map[string]any{}
	for _, t := range tools {
		var schema any = json.RawMessage(`{"type":"object"}`)
		if len(t.InputSchema) > 0 {
			schema = t.InputSchema
		}
		paths["/api/tools/"+t.Name] = map[string]any{
			"post": map[string]any{
				"operationId": t.Name,
				"summary":     firstSentence(t.Description),
				"description": t.Description,
				"requestBody": map[string]any{
					"required": true,
					"content":  map[string]any{"application/json": map[string]any{"schema": schema}},
				},
				"responses": map[string]any{
					"200": map[string]any{
						"description": "Tool result",
						"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
							"type":       "object",
							"properties": map[string]any{"result": map[string]any{"description": "Tool-specific result"}},
						}}},
					},
					"400": errResp("Invalid arguments or tool error"),
					"404": errResp("Unknown tool"),
					"423": errResp("Mpc is paused by the PC owner"),
				},
			},
		}
	}
	return map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "Mpc", "description": "Tools exposed by a Windows PC.", "version": "0.1.0"},
		"servers": []any{map[string]any{"url": base}},
		"paths":   paths,
		"components": map[string]any{"securitySchemes": map[string]any{
			"bearerAuth": map[string]any{"type": "http", "scheme": "bearer"},
		}},
		"security": []any{map[string]any{"bearerAuth": []any{}}},
	}
}

func errResp(desc string) map[string]any {
	return map[string]any{
		"description": desc,
		"content": map[string]any{"application/json": map[string]any{"schema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"error":   map[string]any{"type": "string"},
				"message": map[string]any{"type": "string"},
			},
		}}},
	}
}
