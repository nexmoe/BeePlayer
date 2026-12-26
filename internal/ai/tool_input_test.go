package ai_test

import (
	"errors"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/jsjson"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

func TestMediaToolInput(t *testing.T) {
	t.Run("user sees usable partial tool input while arguments are streaming", func(t *testing.T) {
		// Given incomplete arguments split inside arrays, literals, escapes and numbers.
		for _, tc := range []struct{ partial, want string }{
			{`{"frames":[0,1.5,2e`, `{"frames":[0,1.5,2]}`},
			{`{"frames":[{"start":-2.5,"end":3}, {"start":6,`, `{"frames":[{"start":-2.5,"end":3},{"start":6}]}`},
			{`{"frames":[1,2],"titles":["a","b"],"tag`, `{"frames":[1,2],"titles":["a","b"]}`},
			{`{"video":true,"options":{},"flags":[true,null,fal`, `{"video":true,"options":{},"flags":[true,null,false]}`},
			{`{"options":{"crop":false},"markers":[],"preview":tr`, `{"options":{"crop":false},"markers":[],"preview":true}`},
			{`{"title":"a\"b\u5b57\u4e`, `{"title":"a\"b字"}`},
			{`{"frames":[null],"end":nu`, `{"frames":[null],"end":null}`},
			{`{"caption":"unfinished\`, `{"caption":"unfinished"}`},
		} {
			// When the partial value is parsed.
			got, state := jsjson.ParsePartial(tc.partial)
			// Then the preview retains complete values and closes the unfinished structure.
			if state != jsjson.PartialRepairedParse || jsjson.MarshalString(got) != tc.want {
				t.Errorf("partial %s: got %s (%s), want %s", tc.partial, jsjson.MarshalString(got), state, tc.want)
			}
		}
	})

	// Input comes from the provider as ordered JSON, before tool execution.
	schema := ai.MustValidatedJSONSchema(`{
		"type":"object","required":["frames","format"],"additionalProperties":false,
		"properties":{
			"frames":{"type":"array","minItems":1,"maxItems":2,"items":{
				"type":"object","required":["at"],"properties":{
					"at":{"anyOf":[{"const":"current"},{"type":"number","minimum":0,"maximum":600}]},
					"label":{"allOf":[{"type":"string","minLength":1,"maxLength":4},{"pattern":"^[a-z]+$"}]}
				}
			}},
			"format":{"enum":["png","jpeg"],"default":"png"},
			"width":{"type":["integer","null"]},
			"preview":{"type":"boolean"},
			"tags":{"type":"object","properties":{},"additionalProperties":{"type":"string"}}
		}
	}`)
	t.Run("user gets a default image format and only declared capture options", func(t *testing.T) {
		// Given valid mixed frame positions and an extraneous field from the model.
		in, err := jsjson.DecodeString(`{"extra":1,"preview":true,"width":null,"frames":[{"at":"current","label":"now"},{"at":1.5}],"tags":{"en":"Clip"}}`)
		if err != nil {
			t.Fatal(err)
		}
		// When the tool validates the arguments.
		got, err := schema.ValidateValue(in)
		// Then the default is filled and fields follow schema order.
		want := `{"frames":[{"at":"current","label":"now"},{"at":1.5}],"format":"png","width":null,"preview":true,"tags":{"en":"Clip"}}`
		if err != nil || jsjson.MarshalString(got) != want {
			t.Fatalf("got %s, error %v", jsjson.MarshalString(got), err)
		}
	})

	t.Run("user can identify the field that made a capture request invalid", func(t *testing.T) {
		// Given missing fields, invalid bounds and incompatible values.
		for _, tc := range []struct{ input, path string }{
			{`{}`, "frames"},
			{`{"frames":[]}`, "frames"},
			{`{"frames":[{},{},{}]}`, "frames"},
			{`{"frames":[{}]}`, "frames[0].at"},
			{`{"frames":[{"at":1},{"at":-1}]}`, "frames[1].at"},
			{`{"frames":[{"at":601}]}`, "frames[0].at"},
			{`{"frames":[{"at":1,"label":""}]}`, "frames[0].label"},
			{`{"frames":[{"at":1,"label":"abcde"}]}`, "frames[0].label"},
			{`{"frames":[{"at":1,"label":"#"}]}`, "frames[0].label"},
			{`{"frames":[{"at":1}],"width":1.5}`, "width"},
			{`{"frames":[{"at":1}],"format":"exe"}`, "format"},
			{`{"frames":[{"at":1}],"tags":{"en":false}}`, "tags.en"},
		} {
			in, err := jsjson.DecodeString(tc.input)
			if err != nil {
				t.Fatal(err)
			}
			// When the provider's JSON is validated.
			_, err = schema.ValidateValue(in)
			// Then a typed failure identifies the exact invalid argument.
			var validation *provider.TypeValidationError
			var field *ai.ValidationError
			if !errors.As(err, &validation) || !errors.As(err, &field) || field.Path != tc.path {
				t.Errorf("%s: got %v, want validation failure at %s", tc.input, err, tc.path)
			}
		}
	})
}
