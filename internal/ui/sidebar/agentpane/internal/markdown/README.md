# Agent Markdown

This package keeps the chat renderer private to the Agent sidebar. BeePlayer uses
the retained UI from MyGo v1.0.0-beta.15. Alma's native client uses a different
UI API, so its renderer cannot be imported directly.

The baseline is `github.com/egoist/mygo/ui/markdown` at v1.0.0-beta.15.
The parser and its tests are synced from Alma into `internal/agent/markdownparser`.
The syntax package still comes from MyGo. The reveal timing
comes from Alma `53ed35a2f`, `desktop-native/third_party/mygo/ui/markdown/reveal.go`.
When updating MyGo, retain the frame scheduling in `view.go`, the list and
quote layout in `view.go` and `spans.go`, and the shared column sizing in `table.go`.
The theme, math typesetter and code block controls live in the parent package.
