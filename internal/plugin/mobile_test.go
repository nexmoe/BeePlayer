package plugin

import (
	"strings"
	"testing"

	"github.com/MoeForge/moejs"
)

func TestMobileUtils(t *testing.T) {
	t.Run("user running a plugin gets an explicit error for process execution", func(t *testing.T) {
		// Given the mobile utility API, when a plugin requests a process,
		// then the request fails before resolving any executable or arguments.
		api := new(PluginInstance).utilsForPlatform(true)
		_, err := api["exec"].(moejs.NativeFunc)(nil, moejs.Undefined(), nil)
		if err == nil || !strings.Contains(err.Error(), "mobile") {
			t.Fatalf("exec: %v", err)
		}
	})
}
