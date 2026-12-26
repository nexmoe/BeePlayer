package render

import "testing"

func TestRenderModeFallsBackWithoutHost(t *testing.T) {
	e := NewMPVRenderEngine()
	requested, active := e.RenderModes()
	if requested != RenderModeAuto || active != RenderModeSharedTexture {
		t.Fatalf("initial modes = %v, %v", requested, active)
	}
	if err := e.SetRenderMode(RenderModeNativeUnderlay); err != nil {
		t.Fatal(err)
	}
	requested, active = e.RenderModes()
	if requested != RenderModeNativeUnderlay || active != RenderModeSharedTexture {
		t.Fatalf("fallback modes = %v, %v", requested, active)
	}
	if err := e.SetRenderMode(255); err == nil {
		t.Fatal("accepted invalid mode")
	}
	if err := e.Close(); err != nil {
		t.Fatal(err)
	}
	if err := e.SetRenderMode(RenderModeAuto); err == nil {
		t.Fatal("accepted mode after close")
	}
}
