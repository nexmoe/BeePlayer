package ai_test

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/nexmoe/BeePlayer/internal/ai"
	"github.com/nexmoe/BeePlayer/internal/ai/provider"
)

func TestMediaPrompt(t *testing.T) {
	t.Run("user sends frames and documents to a model with limited URL support", func(t *testing.T) {
		// Given a model that can fetch a video URL but needs inline images.
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/still" {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "image/png")
			io.WriteString(w, "\x89PNG\r\n\x1a\n")
		}))
		defer server.Close()
		frame, err := url.Parse(server.URL + "/still")
		if err != nil {
			t.Fatal(err)
		}
		video := server.URL + "/movie"
		supported := map[string][]*regexp.Regexp{"video/*": {regexp.MustCompile("^" + regexp.QuoteMeta(video) + "$")}}
		doc := provider.DataFromURL("data:application/pdf;base64,JVBERg==")
		input := ai.PromptOptions{
			Instructions: ai.InstructionsMessages(ai.SystemMessage("Describe the clip.")),
			Messages: []ai.ModelMessage{{Role: "user", Parts: []ai.ModelPart{
				ai.TextPart(""), ai.TextPart("Compare"),
				{Type: "image", Data: frame},
				{Type: "file", MediaType: "video/mp4", Data: video},
				{Type: "file", Filename: "script.pdf", Data: &doc},
				{Type: "image", Data: []byte{0xff, 0xd8}},
				{Type: "file", MediaType: "video/mp4", Data: map[string]string{"google": "movie-id"}},
			}}},
		}
		// When converting a mixed prompt to the model's wire representation.
		prompt, err := ai.StandardizePrompt(input)
		if err != nil {
			t.Fatal(err)
		}
		got, err := ai.ConvertToLanguageModelPrompt(t.Context(), prompt, supported, nil)
		if err != nil {
			t.Fatal(err)
		}
		// Then only the unsupported remote image is downloaded, and each asset retains its type.
		if len(got) != 2 || got[0].System != "Describe the clip." || len(got[1].Content) != 6 {
			t.Fatalf("unexpected messages %+v", got)
		}
		parts := got[1].Content
		if parts[0].Text != "Compare" || parts[1].MediaType != "image/png" || string(parts[1].Data.Bytes()) != "\x89PNG\r\n\x1a\n" ||
			parts[2].Data.URL != video || parts[3].MediaType != "application/pdf" || parts[3].Filename != "script.pdf" ||
			string(parts[3].Data.Bytes()) != "%PDF" || parts[4].MediaType != "image/jpeg" || parts[5].Data.Reference["google"] != "movie-id" {
			t.Fatalf("unexpected assets %+v", parts)
		}
	})

	t.Run("user gets a download error when an attachment is unavailable", func(t *testing.T) {
		// Given a deleted frame that cannot be fetched by the provider.
		server := httptest.NewServer(http.NotFoundHandler())
		defer server.Close()
		prompt := ai.StandardizedPrompt{Messages: []ai.ModelMessage{{Role: "user", Parts: []ai.ModelPart{{Type: "image", Data: server.URL}}}}}
		// When the prompt is prepared.
		_, err := ai.ConvertToLanguageModelPrompt(t.Context(), prompt, nil, nil)
		// Then no incomplete request is sent to the model.
		var sdk *ai.SDKError
		if !errors.As(err, &sdk) || sdk.Name() != "AI_DownloadError" || !strings.Contains(sdk.Error(), "404 Not Found") {
			t.Fatalf("expected a 404 download error, got %v", err)
		}
	})

	t.Run("user can continue after a tool returns a frame and a linked clip", func(t *testing.T) {
		// Given two concurrent tool calls with results in reverse order.
		calls := ai.ModelMessage{Role: "assistant", Parts: []ai.ModelPart{
			{Type: "tool-call", ToolName: "frame", ToolCallID: "a"},
			{Type: "tool-call", ToolName: "clip", ToolCallID: "b"},
		}}
		result := func(id string, items ...provider.ToolResultContent) ai.ModelMessage {
			return ai.ModelMessage{Role: "tool", Parts: []ai.ModelPart{{
				Type: "tool-result", ToolCallID: id, Output: &provider.ToolResultOutput{Type: "content", Content: items},
			}}}
		}
		clip := result("b", provider.ToolResultContent{Type: "file-url", URL: "https://example.invalid/clip.MP4?download=1"})
		frame := result("a", provider.ToolResultContent{Type: "text", Text: "Frame 1"},
			provider.ToolResultContent{Type: "file", Data: provider.DataFromURL("data:image/png;base64,iVBORw==")},
			provider.ToolResultContent{Type: "file-data", MediaType: "text/plain", Filename: "notes.txt", Data: provider.DataFromBase64("YWJj")})
		// When the next user message arrives.
		next := ai.UserMessage("Explain this scene")
		convert := func(msgs ...ai.ModelMessage) (provider.Prompt, error) {
			return ai.ConvertToLanguageModelPrompt(t.Context(), ai.StandardizedPrompt{Messages: msgs}, nil, nil)
		}
		got, err := convert(calls, clip, frame, next)
		// Then tool results stay together with media types and filenames intact.
		if err != nil || len(got) != 3 || len(got[1].Content) != 2 {
			t.Fatalf("messages %+v, error %v", got, err)
		}
		linked := got[1].Content[0].Output.Content
		inline := got[1].Content[1].Output.Content
		if len(linked) != 1 || linked[0].MediaType != "video/mp4" || len(inline) != 3 ||
			inline[0].Text != "Frame 1" || inline[1].MediaType != "image/png" || inline[2].Filename != "notes.txt" {
			t.Fatalf("clip %+v, frame %+v", linked, inline)
		}
		for _, msgs := range [][]ai.ModelMessage{{calls, clip}, {calls, clip, next}} {
			_, err := convert(msgs...)
			var missing *ai.MissingToolResultsError
			if !errors.As(err, &missing) || !slices.Equal(missing.ToolCallIDs, []string{"a"}) {
				t.Fatalf("expected missing frame result, got %v", err)
			}
		}
	})
}
