package subtitle

import "testing"

func TestMobileResolver(t *testing.T) {
	t.Run("user keeps a desktop resolver preference when switching to mobile", func(t *testing.T) {
		// Given the enabled preference, when playing on a mobile device,
		// then the resolver stays disabled without changing the desktop preference.
		if builtinYTDL(true, false, true) || !builtinYTDL(true, false, false) || builtinYTDL(true, true, false) {
			t.Error("unexpected resolver policy")
		}
	})
}
