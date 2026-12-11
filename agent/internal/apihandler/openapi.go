package apihandler

import (
	"encoding/json"
	"strings"
	"unicode"

	"mpc/internal/registry"
)

// capRunes cuts s to at most n runes, ending with an ellipsis when cut.
func capRunes(s string, n int) string {
	rs := []rune(s)
	if len(rs) <= n {
		return s
	}
	return string(rs[:n-1]) + "…"
}

// firstSentence returns the first sentence of s (ends at a newline, or at ". " followed by an
// uppercase letter, or at a final period), capped at 300 runes.
func firstSentence(s string) string {
	s = strings.TrimSpace(s)
	rs := []rune(s)
	out := s
	for i, r := range rs {
		if r == '\n' {
			out = string(rs[:i])
			break
		}
		if r == '.' && (i+1 == len(rs) || (rs[i+1] == ' ' && (i+2 == len(rs) || unicode.IsUpper(rs[i+2])))) {
			out = string(rs[:i+1])
			break
		}
	}
	return capRunes(out, 300)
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
				"description": capRunes(t.Description, 300),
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
	doc := map[string]any{
		"openapi": "3.1.0",
		"info":    map[string]any{"title": "Mpc", "description": "Tools exposed by a Windows PC.", "version": "0.1.0"},
		"paths":   paths,
		"components": map[string]any{"securitySchemes": map[string]any{
			"bearerAuth": map[string]any{"type": "http", "scheme": "bearer"},
		}},
		"security": []any{map[string]any{"bearerAuth": []any{}}},
	}
	if base != "" {
		doc["servers"] = []any{map[string]any{"url": base}}
	}
	return doc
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
