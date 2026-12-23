package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

type commandError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *commandError) Error() string { return e.Message }

// Keep stdout available for results, including the last known state of a
// review that timed out. A JSON caller can parse stderr separately.
func WriteError(w io.Writer, args []string, err error) {
	if !jsonRequested(args) {
		fmt.Fprintln(w, "inkspect:", err)
		return
	}
	code := "command_failed"
	var detail *commandError
	if errors.As(err, &detail) {
		code = detail.Code
	}
	_ = json.NewEncoder(w).Encode(map[string]commandError{"error": {code, err.Error()}})
}

// Also recognize the requested output mode on argument validation failures.
func jsonRequested(args []string) bool {
	for i := 0; i < len(args); i++ {
		if args[i] == "--" {
			break
		}
		if !strings.HasPrefix(args[i], "--") {
			continue
		}
		key, value, inline := strings.Cut(args[i][2:], "=")
		if !inline && valueFlags[key] && i+1 < len(args) {
			i++
			value = args[i]
		}
		if key == "format" {
			return value == "json"
		}
	}
	return false
}
