package config

import (
	"encoding/json"
	"testing"
)

func TestRenderModePreference(t *testing.T) {
	for input, want := range map[string]RenderMode{
		`0`: RenderModeAuto, `"nativeUnderlay"`: RenderModeNativeUnderlay,
		`"Shared Texture"`: RenderModeSharedTexture,
	} {
		var mode RenderMode
		if err := json.Unmarshal([]byte(input), &mode); err != nil || mode != want {
			t.Errorf("decode %s = %v, %v", input, mode, err)
		}
	}
	var mode RenderMode
	if err := json.Unmarshal([]byte(`99`), &mode); err == nil {
		t.Fatal("accepted unsupported render mode")
	}
}
