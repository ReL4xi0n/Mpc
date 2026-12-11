package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"time"

	"mpc/internal/tools"
)

const searchDeadline = 20 * time.Second

func decode(args json.RawMessage, v any) error {
	if err := json.Unmarshal(args, v); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

// typed wraps a handler taking decoded args of type A.
func typed[A any](f func(ctx context.Context, a A) (any, error)) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		if raw == nil { // schema cross-check probe (see argTypeOf); Call never passes nil
			return reflect.TypeFor[A](), nil
		}
		var a A
		if err := decode(raw, &a); err != nil {
			return nil, err
		}
		return f(ctx, a)
	}
}

// targetOf builds a Target func returning the named string field(s) joined by " -> ".
func targetOf(fields ...string) func(json.RawMessage) string {
	return func(raw json.RawMessage) string {
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil {
			return ""
		}
		out := ""
		for _, f := range fields {
			if s, ok := m[f].(string); ok && s != "" {
				if out != "" {
					out += " -> "
				}
				out += s
			}
		}
		return out
	}
}

func schema(props string, required ...string) json.RawMessage {
	req := "[]"
	if len(required) > 0 {
		b, _ := json.Marshal(required)
		req = string(b)
	}
	return json.RawMessage(`{"type":"object","properties":{` + props + `},"required":` + req + `,"additionalProperties":false}`)
}

const pathNote = " Paths must be absolute Windows paths (for example C:\\Users\\me\\file.txt); '~' expands to the user's home folder and '/' is accepted as a separator. Relative paths are rejected."

type pathArgs struct {
	Path string `json:"path"`
}

type srcDstArgs struct {
	Src       string `json:"src"`
	Dst       string `json:"dst"`
	Overwrite bool   `json:"overwrite"`
}

func ok() map[string]any { return map[string]any{"ok": true} }

// Builtin returns the 13 built-in tools.
func Builtin() []ToolSpec {
	return []ToolSpec{
		{
			Name:        "list_dir",
			Description: "List the entries (files, folders, symlinks) of a directory on the user's Windows PC, with type, size and modification time." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path of the directory."}`, "path"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a pathArgs) (any, error) {
				es, err := tools.ListDir(a.Path)
				if err != nil {
					return nil, err
				}
				if es == nil {
					es = []tools.Entry{}
				}
				return map[string]any{"entries": es}, nil
			}),
		},
		{
			Name:        "read_file",
			Description: "Read a file. Text files are returned as UTF-8 text (capped at 2 MiB); use offset (1-based first line) and limit (number of lines, 0 = to the end) to read a slice of a large file. Binary files are returned base64-encoded (encoding \"base64\", capped at 5 MiB)." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path of the file."},"offset":{"type":"integer","description":"1-based first line to return (text files). Default 1."},"limit":{"type":"integer","description":"Maximum number of lines to return; 0 or omitted means to the end."}`, "path"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a struct {
				Path   string `json:"path"`
				Offset int    `json:"offset"`
				Limit  int    `json:"limit"`
			}) (any, error) {
				return tools.ReadFile(a.Path, a.Offset, a.Limit)
			}),
		},
		{
			Name:        "write_file",
			Description: "Create or overwrite a file with the given content (parent folders are created as needed). encoding is \"utf-8\" (default) for text, or \"base64\" when content is base64-encoded binary data." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path of the file to write."},"content":{"type":"string","description":"File content (text, or base64 when encoding is base64)."},"encoding":{"type":"string","enum":["utf-8","base64"],"description":"How content is encoded. Default utf-8."}`, "path", "content"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a struct {
				Path     string `json:"path"`
				Content  string `json:"content"`
				Encoding string `json:"encoding"`
			}) (any, error) {
				n, err := tools.WriteFile(a.Path, a.Content, a.Encoding)
				if err != nil {
					return nil, err
				}
				return map[string]any{"bytes_written": n}, nil
			}),
		},
		{
			Name:        "edit_file",
			Description: "Replace text in an existing UTF-8 file. old_text must match exactly; it must occur exactly once unless replace_all is true. Returns the number of replacements." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path of the file."},"old_text":{"type":"string","description":"Exact text to find."},"new_text":{"type":"string","description":"Replacement text."},"replace_all":{"type":"boolean","description":"Replace every occurrence. Default false."}`, "path", "old_text", "new_text"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a struct {
				Path       string `json:"path"`
				OldText    string `json:"old_text"`
				NewText    string `json:"new_text"`
				ReplaceAll bool   `json:"replace_all"`
			}) (any, error) {
				n, err := tools.EditFile(a.Path, a.OldText, a.NewText, a.ReplaceAll)
				if err != nil {
					return nil, err
				}
				return map[string]any{"replacements": n}, nil
			}),
		},
		{
			Name:        "create_dir",
			Description: "Create a directory, including any missing parent folders. Succeeds if it already exists." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path of the directory to create."}`, "path"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a pathArgs) (any, error) {
				if err := tools.CreateDir(a.Path); err != nil {
					return nil, err
				}
				return ok(), nil
			}),
		},
		{
			Name:        "move",
			Description: "Move or rename a file or folder from src to dst. Fails if dst exists unless overwrite is true." + pathNote,
			InputSchema: schema(`"src":{"type":"string","description":"Absolute source path."},"dst":{"type":"string","description":"Absolute destination path."},"overwrite":{"type":"boolean","description":"Replace dst if it exists. Default false."}`, "src", "dst"),
			Target:      targetOf("src", "dst"),
			Handler: typed(func(_ context.Context, a srcDstArgs) (any, error) {
				if err := tools.Move(a.Src, a.Dst, a.Overwrite); err != nil {
					return nil, err
				}
				return ok(), nil
			}),
		},
		{
			Name:        "copy",
			Description: "Copy a file or folder (recursively) from src to dst. Fails if dst exists unless overwrite is true." + pathNote,
			InputSchema: schema(`"src":{"type":"string","description":"Absolute source path."},"dst":{"type":"string","description":"Absolute destination path."},"overwrite":{"type":"boolean","description":"Replace dst if it exists. Default false."}`, "src", "dst"),
			Target:      targetOf("src", "dst"),
			Handler: typed(func(_ context.Context, a srcDstArgs) (any, error) {
				if err := tools.Copy(a.Src, a.Dst, a.Overwrite); err != nil {
					return nil, err
				}
				return ok(), nil
			}),
		},
		{
			Name:        "delete",
			Description: "Delete a file or folder. Folders that are not empty require recursive=true. Refuses to delete drive roots and the user's home folder." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path to delete."},"recursive":{"type":"boolean","description":"Delete a non-empty folder with its contents. Default false."}`, "path"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a struct {
				Path      string `json:"path"`
				Recursive bool   `json:"recursive"`
			}) (any, error) {
				if err := tools.Delete(a.Path, a.Recursive); err != nil {
					return nil, err
				}
				return ok(), nil
			}),
		},
		{
			Name:        "file_info",
			Description: "Get metadata for a file or folder: type, size, created and modified times, read-only flag." + pathNote,
			InputSchema: schema(`"path":{"type":"string","description":"Absolute path."}`, "path"),
			Target:      targetOf("path"),
			Handler: typed(func(_ context.Context, a pathArgs) (any, error) {
				return tools.FileInfo(a.Path)
			}),
		},
		{
			Name:        "search_files",
			Description: "Find files and folders by name under a root folder using a glob pattern (for example \"*.pdf\"). Returns at most max_results results (default 200); stops after 20 seconds, returning what was found so far. truncated=true means the limit or the time budget was hit." + pathNote,
			InputSchema: schema(`"root":{"type":"string","description":"Absolute folder to search under."},"pattern":{"type":"string","description":"Glob matched against names, e.g. *.txt."},"max_results":{"type":"integer","description":"Maximum number of paths to return."}`, "root", "pattern"),
			Target:      targetOf("root", "pattern"),
			Handler: typed(func(ctx context.Context, a struct {
				Root       string `json:"root"`
				Pattern    string `json:"pattern"`
				MaxResults int    `json:"max_results"`
			}) (any, error) {
				ctx, cancel := context.WithTimeout(ctx, searchDeadline)
				defer cancel()
				paths, trunc, err := tools.SearchFiles(ctx, a.Root, a.Pattern, a.MaxResults)
				if err != nil {
					return nil, err
				}
				if paths == nil {
					paths = []string{}
				}
				return map[string]any{"paths": paths, "truncated": trunc}, nil
			}),
		},
		{
			Name:        "search_content",
			Description: "Search text inside files under a root folder for a substring. Optionally restrict to files whose name matches name_glob. Returns path, line number and line text per match. Returns at most max_results results (default 200); stops after 20 seconds, returning what was found so far. truncated=true means the limit or the time budget was hit." + pathNote,
			InputSchema: schema(`"root":{"type":"string","description":"Absolute folder to search under."},"query":{"type":"string","description":"Text to look for."},"name_glob":{"type":"string","description":"Only search files whose name matches this glob, e.g. *.go."},"case_sensitive":{"type":"boolean","description":"Default false."},"max_results":{"type":"integer","description":"Maximum number of matches to return."}`, "root", "query"),
			Target:      targetOf("root", "query"),
			Handler: typed(func(ctx context.Context, a struct {
				Root          string `json:"root"`
				Query         string `json:"query"`
				NameGlob      string `json:"name_glob"`
				CaseSensitive bool   `json:"case_sensitive"`
				MaxResults    int    `json:"max_results"`
			}) (any, error) {
				ctx, cancel := context.WithTimeout(ctx, searchDeadline)
				defer cancel()
				ms, trunc, err := tools.SearchContent(ctx, a.Root, a.Query, a.NameGlob, a.CaseSensitive, a.MaxResults)
				if err != nil {
					return nil, err
				}
				if ms == nil {
					ms = []tools.Match{}
				}
				return map[string]any{"matches": ms, "truncated": trunc}, nil
			}),
		},
		{
			Name:        "run_command",
			Description: "Run a shell command on the user's Windows PC and return exit_code, stdout, stderr, timed_out and truncated. The default shell is PowerShell (shell: \"powershell\" | \"cmd\"). timeout_sec defaults to 60 and is capped at 600; stdout and stderr are each capped at 1 MiB. cwd is an optional absolute working directory ('~' allowed). To return a specific exit code from PowerShell, end the command with `exit N` (otherwise PowerShell -Command reports only success or failure based on $?).",
			InputSchema: schema(`"command":{"type":"string","description":"Command line to run."},"shell":{"type":"string","enum":["powershell","cmd"],"description":"Default powershell."},"cwd":{"type":"string","description":"Absolute working directory. Default: user's home."},"timeout_sec":{"type":"integer","description":"Timeout in seconds. Default 60, max 600."}`, "command"),
			Target:      targetOf("command"),
			Handler: typed(func(ctx context.Context, a struct {
				Command    string `json:"command"`
				Shell      string `json:"shell"`
				Cwd        string `json:"cwd"`
				TimeoutSec int    `json:"timeout_sec"`
			}) (any, error) {
				return tools.RunCommand(ctx, a.Command, a.Shell, a.Cwd, a.TimeoutSec)
			}),
		},
		{
			Name:        "system_info",
			Description: "Get basic facts about the user's PC: OS, hostname, user name, home folder, available drives and the Desktop, Documents and Downloads folder paths. Useful for orienting before using paths.",
			InputSchema: schema(``),
			Target:      func(json.RawMessage) string { return "" },
			Handler: func(context.Context, json.RawMessage) (any, error) {
				return tools.SystemInfo(), nil
			},
		},
	}
}
