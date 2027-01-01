package vfs

import "testing"

func TestCategoryMatchesUseDeclaredIndexedValues(t *testing.T) {
	schema := PluginLibrarySchema{
		Filters: []PluginLibraryField{{ID: "section", Label: "Section"}},
		Categories: []PluginLibraryField{
			{ID: "animation", Label: "Animation", Match: &PluginCategoryMatch{Filter: "section", Value: "Anime"}, Separate: true},
			{ID: "vod", Label: "Online"},
		},
	}
	if err := schema.Validate(); err != nil {
		t.Fatal(err)
	}
	entry := Entry{Categories: []string{"vod", "animation"}, Filters: map[string][]string{"section": {"Anime extras"}}}
	original := schema.Classify("plugin", "key", "Demo", entry)
	if len(original.Categories) != 1 || original.Categories[0].ID != "vod" {
		t.Fatalf("inexact value matched: %+v", original)
	}
	entry.Filters["section"] = []string{"Action", " Anime "}
	current := schema.Classify("plugin", "key", "Demo", entry)
	if len(current.Categories) != 2 || !current.Categories[0].Separate || current.Categories[1].Order != 1 {
		t.Fatalf("wrong category order: %+v", current)
	}
	schema.Categories = schema.Categories[1:]
	if after := schema.ApplyCategories(current); len(after.Categories) != 1 || after.Categories[0].Order != 0 || len(current.Categories) != 2 {
		t.Fatal("schema change lost the explicit tab or mutated the indexed classification")
	}
	schema.Categories[0].Match = &PluginCategoryMatch{Filter: "undeclared", Value: "Anime"}
	if schema.Validate() == nil {
		t.Fatal("unknown filter accepted")
	}
}
