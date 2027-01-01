package plugin

import (
	"io/fs"
	"os"
)

// Core built-in plugins are host-backed native sources or providers that are
// always active without starting a script instance.
func (p *ManagedPlugin) nativeBuiltin() bool {
	return p.Builtin
}

// A shipped script always runs from the binary. Installed plugins retain
// their directory handle and os.Root path confinement for the instance lifetime.
type bundleRoot struct {
	fs.FS
	dir *os.Root
}

func openBundleRoot(path string, embedded fs.FS) (bundleRoot, error) {
	if embedded != nil {
		return bundleRoot{FS: embedded}, nil
	}
	dir, err := os.OpenRoot(path)
	if err != nil {
		return bundleRoot{}, err
	}
	return bundleRoot{FS: dir.FS(), dir: dir}, nil
}

func (r bundleRoot) Close() error {
	if r.dir != nil {
		return r.dir.Close()
	}
	return nil
}

// ReadAsset reads a bundle-relative file for the host.
func (p *ManagedPlugin) ReadAsset(name string) ([]byte, error) {
	root, err := openBundleRoot(p.Root, p.assets)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	return fs.ReadFile(root, name)
}
