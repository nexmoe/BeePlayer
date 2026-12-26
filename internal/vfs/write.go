package vfs

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"strings"
	"time"
)

// WritableProvider optionally adds whole-object writes to a Provider. Size is
// the exact byte count, or -1 when unknown. The parent must already exist on
// directory-based providers.
type WritableProvider interface {
	Provider
	Put(ctx context.Context, name string, r io.Reader, size int64) error
}

type contextReader struct {
	ctx context.Context
	io.Reader
}

func (r contextReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(p)
}

func copyObject(ctx context.Context, w io.Writer, r io.Reader, size int64) error {
	if r == nil || size < -1 {
		return fs.ErrInvalid
	}
	reader := contextReader{ctx, r}
	if size < 0 {
		_, err := io.Copy(w, reader)
		return err
	}
	if _, err := io.CopyN(w, reader, size); err != nil {
		return err
	}
	var extra [1]byte
	if n, err := io.ReadFull(reader, extra[:]); n != 0 || err != io.EOF {
		if err != nil {
			return err
		}
		return errors.New("VFS write exceeds declared size")
	}
	return nil
}

func stageObject(ctx context.Context, r io.Reader, size int64, w io.Writer) (*os.File, int64, func(), error) {
	f, err := os.CreateTemp("", "beeplayer-vfs-*")
	if err != nil {
		return nil, 0, nil, err
	}
	cleanup := func() { f.Close(); os.Remove(f.Name()) }
	var target io.Writer = f
	if w != nil {
		target = io.MultiWriter(f, w)
	}
	if err := copyObject(ctx, target, r, size); err != nil {
		cleanup()
		return nil, 0, nil, err
	}
	n, err := f.Seek(0, io.SeekCurrent)
	if err != nil {
		cleanup()
		return nil, 0, nil, err
	}
	return f, n, cleanup, nil
}

func (l *Local) Put(ctx context.Context, name string, r io.Reader, size int64) error {
	clean, native, err := localName(name)
	if err != nil || clean == "" {
		return fs.ErrInvalid
	}
	_, temp, err := localName(path.Join(path.Dir(clean), ".beeplayer-"+rand.Text()))
	if err != nil {
		return err
	}
	f, err := l.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer l.root.Remove(temp)
	err = copyObject(ctx, f, r, size)
	if err == nil {
		err = f.Sync()
	}
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return l.root.Rename(temp, native)
}

func (s *S3) Put(ctx context.Context, name string, r io.Reader, size int64) error {
	name, err := CleanPath(name)
	if err != nil || name == "" {
		return fs.ErrInvalid
	}
	hash := sha256.New()
	f, n, cleanup, err := stageObject(ctx, r, size, hash)
	if err != nil {
		return err
	}
	defer cleanup()
	u := appendURL(s.base, s.key(name))
	u.RawPath = awsEscape(u.Path, true)
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, u.String(), io.NewSectionReader(f, 0, n))
	if err != nil {
		return fs.ErrInvalid
	}
	req.ContentLength = n
	if n == 0 {
		req.Body = http.NoBody
	}
	req.Header.Set("X-Amz-Content-Sha256", hex.EncodeToString(hash.Sum(nil)))
	if s.cfg.AccessKeyID != "" {
		signS3(req, s.cfg.Region, s.cfg.AccessKeyID, s.cfg.SecretAccessKey, s.cfg.SessionToken, time.Now())
	}
	resp, err := doHTTP(s.client, req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return statusError(resp)
	}
	s.mu.Lock()
	clear(s.dirs)
	s.mu.Unlock()
	return nil
}

func (d *WebDAV) Put(ctx context.Context, name string, r io.Reader, size int64) error {
	name, err := CleanPath(name)
	if err != nil || name == "" {
		return fs.ErrInvalid
	}
	f, n, cleanup, err := stageObject(ctx, r, size, nil)
	if err != nil {
		return err
	}
	defer cleanup()
	resp, err := d.send(ctx, http.MethodPut, appendURL(d.base, name), nil, f, n)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return statusError(resp)
	}
	return nil
}

func (s *SMB) Put(ctx context.Context, name string, r io.Reader, size int64) error {
	clean, err := CleanPath(name)
	if err != nil || clean == "" || s.cfg.Share == "" && !strings.Contains(clean, "/") {
		return fs.ErrInvalid
	}
	share, filename, err := s.location(clean)
	if err != nil || share == "" || filename == "" {
		return fs.ErrInvalid
	}
	staged, n, cleanup, err := stageObject(ctx, r, size, nil)
	if err != nil {
		return err
	}
	defer cleanup()
	_, err = smbCall(ctx, s, func(c *smbConnection) (struct{}, bool, error) {
		var result struct{}
		mounted, err := c.mount(ctx, share)
		if err != nil {
			return result, false, err
		}
		temp := filename[:strings.LastIndex(filename, "\\")+1] + ".beeplayer-" + rand.Text()
		f, err := mounted.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			return result, false, err
		}
		defer func() {
			if temp != "" {
				cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
				defer cancel()
				_ = mounted.WithContext(cleanupCtx).Remove(temp)
			}
		}()
		_, err = io.Copy(f, contextReader{ctx, io.NewSectionReader(staged, 0, n)})
		if err == nil {
			err = f.Sync()
		}
		if err = errors.Join(err, f.Close()); err != nil {
			return result, false, err
		}
		err = mounted.Rename(temp, filename)
		if errors.Is(err, fs.ErrExist) {
			info, statErr := mounted.Lstat(filename)
			if statErr != nil && !errors.Is(statErr, fs.ErrNotExist) {
				return result, false, statErr
			}
			if statErr == nil && !info.Mode().IsRegular() {
				return result, false, fs.ErrInvalid
			}
			// The SMB client exposes a non-replacing rename. Keep the old
			// file intact until the replacement has been fully written.
			if removeErr := mounted.Remove(filename); removeErr != nil && !errors.Is(removeErr, fs.ErrNotExist) {
				return result, false, removeErr
			}
			err = mounted.Rename(temp, filename)
		}
		if err == nil {
			temp = ""
		}
		return result, false, err
	})
	return err
}
