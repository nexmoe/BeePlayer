package library

import (
	"io/fs"

	"github.com/egoist/mygo"
)

const sourceSecretService = "io.beeplayer.app.sources"

// SetSourceSecret stores serialized credential material in the OS credential
// store. Keep only ref in Source.SecretRef and supply the credentials to
// the protocol constructor when opening a source.
func SetSourceSecret(ref string, data []byte) error {
	if ref == "" || len(data) == 0 {
		return fs.ErrInvalid
	}
	return mygo.Secrets.Service(sourceSecretService).Set(ref, data)
}

func GetSourceSecret(ref string) ([]byte, error) {
	return mygo.Secrets.Service(sourceSecretService).Get(ref)
}

func DeleteSourceSecret(ref string) error {
	return mygo.Secrets.Service(sourceSecretService).Delete(ref)
}
