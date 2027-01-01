package plugin

import (
	"runtime"
	"testing"
	"time"
)

func TestUtilsExec(t *testing.T) {
	t.Run("user plugin runs an allowed command asynchronously", func(t *testing.T) {
		// Given a plugin allowed to use the filesystem.
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Manifest: Manifest{Permissions: []string{PermissionFileSystem}}})
		if e != nil {
			t.Fatal(e)
		}
		defer i.Close()
		// When it runs the Go version command without a shell.
		_, e = i.Eval(`globalThis.execResult='pending';beeplayer.utils.exec('go',['version']).then(x=>execResult=x.status===0 && x.stdout.startsWith('go version')?'ok':'bad',e=>execResult=String(e))`)
		if e != nil {
			t.Fatal(e)
		}
		// Then the process result is returned to JavaScript.
		deadline := time.After(10 * time.Second)
		for {
			v, e := i.Eval(`execResult`)
			if e != nil {
				t.Fatal(e)
			}
			if v == "ok" {
				break
			}
			select {
			case <-deadline:
				t.Fatalf("exec %v", v)
			default:
				runtime.Gosched()
			}
		}
	})
}
