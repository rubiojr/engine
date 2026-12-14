// Copyright (c) the go-webengine/engine authors.
// SPDX-License-Identifier: BSD-3-Clause

package js

import (
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/go-webengine/engine/dom"
)

// A page's script must not make the engine open a local file: a source map
// comment that names a pipe nobody writes to would hang the load on it.
func TestScriptsDoNotLoadSourceMaps(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "map")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Skipf("no named pipes here: %v", err)
	}
	comment := "\n//# sourceMappingURL=file://" + pipe + "\n"
	for name, src := range map[string]string{
		"script":   "window.ran = 1;" + comment,
		"eval":     "eval(" + quote("window.ran = 1;"+comment) + ");",
		"function": "new Function(" + quote("window.ran = 1;"+comment) + ")();",
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan Result, 1)
			go func() {
				doc, err := dom.Parse(`<html><body><script>` + src + `</script></body></html>`)
				if err != nil {
					done <- Result{Err: err}
					return
				}
				done <- Run(doc, Options{})
			}()
			select {
			case res := <-done:
				if res.ScriptsRun != 1 || res.ScriptsFailed != 0 {
					t.Fatalf("scripts run %d, failed %d; want 1 and 0", res.ScriptsRun, res.ScriptsFailed)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("the script is stuck opening the file its source map comment names")
			}
		})
	}
}

func quote(s string) string {
	out := []byte{'"'}
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '\n':
			out = append(out, '\\', 'n')
		case '"', '\\':
			out = append(out, '\\', c)
		default:
			out = append(out, c)
		}
	}
	return string(append(out, '"'))
}
