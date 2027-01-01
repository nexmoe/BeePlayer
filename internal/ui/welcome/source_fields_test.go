package welcome

import (
	"encoding/json"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestConditionalSourceForm(t *testing.T) {
	// Given a source with a ready-to-use preset and a custom URL option.
	var schema PluginSourceSchema
	err := json.Unmarshal([]byte(`{"pluginID":"example.vod","label":"Movies","defaultName":"My movies","fields":[
 {"key":"mode","label":"Mode","type":"select","default":"all","choices":[{"label":"All movies","value":"all"},{"label":"Custom","value":"custom"}],"legacyLabels":{"old":"Existing service"}},
 {"key":"url","type":"secret","label":"Service URL","required":true,"visibleWhen":{"key":"mode","values":["custom"]}}
 ]}`), &schema)
	if err != nil {
		t.Fatal(err)
	}
	schemas := func() []PluginSourceSchema { return []PluginSourceSchema{schema} }
	cfg, hist, lib, srcs, dls := makeFullFixture(t)
	w := New(WelcomeDeps{Config: cfg, History: hist, Library: lib, Sources: srcs, Downloads: dls, PluginSourceSchemas: schemas})
	tt := ui.NewTester(w.View(), 1100, 860)
	defer tt.Close()
	tt.Frame()
	w.openAddPluginSourceModal(schema)
	tt.Frame()
	// When a user opens it, then the preset can be saved without credentials.
	form := w.sourceForm
	if _, ok := tt.Find("Service URL"); ok || form.toConfig(schemas()).Name != "My movies" {
		t.Fatal("expected a named preset without a URL field")
	}
	mode := form.getPluginFieldSig(schema.PluginID, "mode", "")
	mode.Set("custom")
	tt.Frame()
	if _, ok := tt.Find("Service URL"); !ok {
		t.Fatal("custom URL missing")
	}
	w.submitSourceForm()
	if form.errMsg.Peek() == "" {
		t.Fatal("missing custom URL not validated")
	}
	form.getPluginFieldSig(schema.PluginID, "url", "").Set("https://private.example")
	mode.Set("all")
	tt.Frame()
	// Then a typed URL does not follow a user back to the preset.
	if _, ok := tt.Find("Service URL"); ok {
		t.Fatal("URL still visible")
	}
	if _, ok := form.toConfig(schemas()).PluginFields["url"]; ok {
		t.Fatal("hidden URL submitted")
	}
	w.submitSourceForm()
	if form.errMsg.Peek() != "" || w.sourceModalOpen.Peek() {
		t.Fatal("preset could not be saved", form.errMsg.Peek())
	}
	assertReactiveClean(t, tt)
}
