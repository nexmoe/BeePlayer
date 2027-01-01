package nas

import (
	"testing"

	"github.com/nexmoe/BeePlayer/internal/vfs"
)

func TestNASShareScope(t *testing.T) {
	// Given a user who wants to browse the list of shares before choosing one.
	c := vfs.SourceConfig{Kind: vfs.SourceXiaomi, Host: "[fd00::3]", Username: "user", Password: "secret"}
	preview, err := ShareConfig(c, true)
	if err != nil || preview.Host != "fd00::3" || preview.Port != "445" || preview.Username != "" || preview.Password != "" {
		t.Fatal("invalid preview settings", err)
	}
	// Only preview may enumerate all shares. Saving must scope the reader.
	if _, err := ShareConfig(c, false); err == nil {
		t.Fatal("accepted a whole-device subscription")
	}
	c.Share, c.ExportPath = "Media #1", "Shows"
	p, err := OpenShare(t.Context(), "test", c, vfs.SourceCredentials{Username: c.Username, Password: c.Password})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	if _, writable := p.(vfs.WritableProvider); writable {
		t.Fatal("NAS connector exposed SMB writes")
	}
	for _, host := range []string{"[]", "[example.org]", "[fd00::3", "nas:445", "smb://nas", "user@nas", "nas/Media"} {
		bad := c
		bad.Host = host
		if _, err := ShareConfig(bad, true); err == nil {
			t.Errorf("accepted host %q", host)
		}
	}
	for _, folder := range []string{"../private", "Shows/../private", "C:/Media"} {
		bad := c
		bad.ExportPath = folder
		if _, err := ShareConfig(bad, false); err == nil {
			t.Errorf("accepted folder %q", folder)
		}
	}
}
