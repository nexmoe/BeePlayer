package plugin

import "testing"

// This stateful host adapter will need a contract test against the real subtitle service.
type subtitleTestHost struct{ providers map[string]SubtitleProvider }

func (h *subtitleTestHost) RegisterProvider(p SubtitleProvider) error {
	h.providers[p.ID] = p
	return nil
}
func (h *subtitleTestHost) UnregisterProvider(id string) error { delete(h.providers, id); return nil }
func TestSubtitleProvider(t *testing.T) {
	t.Run("user plugin registers an asynchronous subtitle search provider", func(t *testing.T) {
		// Given a plugin and subtitle service.
		host := &subtitleTestHost{providers: map[string]SubtitleProvider{}}
		i, e := NewInstance(InstanceOptions{Root: t.TempDir(), Subtitle: host})
		if e != nil {
			t.Fatal(e)
		}
		// When the plugin registers a provider and the service searches.
		_, e = i.Eval(`beeplayer.subtitle.registerProvider('demo',{async search(){return [beeplayer.subtitle.item({id:7},{name:'English'})]},async download(item){return ['@tmp/'+item.data.id+'.srt']}})`)
		if e != nil {
			t.Fatal(e)
		}
		p, ok := host.providers["demo"]
		if !ok {
			t.Fatal("provider not registered")
		}
		result, e := p.Search(nil)
		if e != nil {
			t.Fatal(e)
		}
		// Then its subtitle data reaches the service and can be used for download.
		downloaded, e := p.Download(valuesForDownload(result))
		if e != nil || len(downloaded) != 1 || downloaded[0] != "@tmp/7.srt" {
			t.Fatalf("download %v %v", downloaded, e)
		}
		// Then the provider unregisters on close.
		values, ok := result.([]any)
		if !ok || len(values) != 1 {
			t.Fatalf("search %#v", result)
		}
		entry, ok := values[0].(map[string]any)
		if !ok || entry["data"].(map[string]any)["id"] != int64(7) {
			t.Fatalf("item %#v", values[0])
		}
		if e = i.Close(); e != nil {
			t.Fatal(e)
		}
		if len(host.providers) != 0 {
			t.Fatal("provider still registered")
		}
	})
}

func valuesForDownload(v any) any {
	values, ok := v.([]any)
	if !ok || len(values) == 0 {
		return nil
	}
	return values[0]
}
