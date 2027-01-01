module github.com/nexmoe/BeePlayer

go 1.27.4

require (
	github.com/MoeForge/moejs v0.2.0-alpha.6
	github.com/bluenviron/mediacommon/v2 v2.11.0
	github.com/ebitengine/purego v0.11.3
	github.com/egoist/mygo v1.0.0-beta.20
	github.com/go-text/typesetting v0.3.5
	github.com/hirochachacha/go-smb2 v1.1.0
	github.com/kubai087/kubai-icons/packages/mygo v0.33.0
	github.com/pkg/sftp v1.13.10
	golang.org/x/crypto v0.57.0
	golang.org/x/image v0.49.0
	golang.org/x/net v0.59.0
	golang.org/x/sys v0.51.0
	golang.org/x/text v0.45.0
)

require (
	github.com/MoeForge/moego v0.1.0-alpha.3 // indirect
	github.com/cloudflare/circl v1.6.2 // indirect
	github.com/geoffgarside/ber v1.1.0 // indirect
	github.com/kr/fs v0.1.0 // indirect
)

// Temporary MyGo v1.0.0-beta.20 compatibility adapter for kubai-icons v0.33.0 (built against mygo v0.8.3).
replace github.com/kubai087/kubai-icons/packages/mygo => ./internal/ui/settings/kubaicompat
