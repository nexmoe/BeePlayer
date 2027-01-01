package extman

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"

	"github.com/nexmoe/BeePlayer/internal/platform"
)

const (
	DecoderABI  = 1
	DecoderBRAW = "beeplayer.ext.decoder-braw"
	DecoderSeq  = "beeplayer.ext.decoder-seq"
)

// DecoderCapabilities are advertised by an installed decoder helper.
// Extensions are lowercase suffixes including the leading period.
type DecoderCapabilities struct {
	Extensions []string `json:"extensions"`
	Sequence   bool     `json:"sequence"`
	Audio      bool     `json:"audio"`
	Seek       bool     `json:"seek"`
}

// DecoderDescriptor describes a verified executable installed by extman.
// The host has no SDK entry points. ABI 1 helpers run in a child process,
// listen on BEEPLAYER_LISTEN and serve lossless media over loopback.
type DecoderDescriptor struct {
	ID           string              `json:"id"`
	ABI          int                 `json:"abi"`
	Executable   string              `json:"executable"`
	Capabilities DecoderCapabilities `json:"capabilities"`
}

var decoderSuffix = regexp.MustCompile(`^\.[a-z0-9]+$`)

func (d DecoderDescriptor) Validate() error {
	if !validID(d.ID) || !strings.HasPrefix(d.ID, "beeplayer.ext.decoder-") || d.ABI != DecoderABI {
		return fmt.Errorf("invalid decoder ID or ABI: %w", fs.ErrInvalid)
	}
	if !filepath.IsAbs(d.Executable) || strings.ContainsRune(d.Executable, '\x00') {
		return fmt.Errorf("invalid decoder executable: %w", fs.ErrInvalid)
	}
	caps := d.Capabilities
	if len(caps.Extensions) == 0 || d.ID == DecoderSeq && !caps.Sequence ||
		d.ID == DecoderBRAW && (caps.Sequence || len(caps.Extensions) != 1 || caps.Extensions[0] != ".braw") {
		return fmt.Errorf("invalid decoder capabilities: %w", fs.ErrInvalid)
	}
	seen := make(map[string]bool)
	for _, ext := range caps.Extensions {
		if !decoderSuffix.MatchString(ext) || seen[ext] || ext == ".braw" && d.ID != DecoderBRAW {
			return fmt.Errorf("invalid decoder extension %q: %w", ext, fs.ErrInvalid)
		}
		seen[ext] = true
	}
	return nil
}

// NewRunner prepares the existing process supervisor. Only Acquire starts
// the helper. Media paths are never interpolated into command lines.
func (d DecoderDescriptor) NewRunner() (*ProcessRunner, error) {
	if err := d.Validate(); err != nil {
		return nil, err
	}
	return NewProcessRunner(ProcessOptions{
		Executable: d.Executable, Loopback: true,
		Environment: []string{fmt.Sprintf("BEEPLAYER_DECODER_ABI=%d", d.ABI)},
	})
}

type decoderRoute struct {
	suffix   string
	sequence bool
}

// DecoderRegistry's zero value has no installed helpers. A probe miss leaves
// the file to the native media pipeline.
type DecoderRegistry struct {
	mu     sync.RWMutex
	routes map[decoderRoute]DecoderDescriptor
}

func NewDecoderRegistry() *DecoderRegistry { return &DecoderRegistry{} }

func (r *DecoderRegistry) Register(d DecoderDescriptor) error {
	if platform.IsMobile() {
		return fmt.Errorf("decoder extensions: %w", errors.ErrUnsupported)
	}
	if err := d.Validate(); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, installed := range r.routes {
		if installed.ID == d.ID {
			return fmt.Errorf("decoder %s: %w", d.ID, fs.ErrExist)
		}
	}
	for _, ext := range d.Capabilities.Extensions {
		if _, ok := r.routes[decoderRoute{ext, d.Capabilities.Sequence}]; ok {
			return fmt.Errorf("decoder route %s: %w", ext, fs.ErrExist)
		}
	}
	if r.routes == nil {
		r.routes = make(map[decoderRoute]DecoderDescriptor)
	}
	d.Capabilities.Extensions = slices.Clone(d.Capabilities.Extensions)
	for _, ext := range d.Capabilities.Extensions {
		r.routes[decoderRoute{ext, d.Capabilities.Sequence}] = d
	}
	return nil
}

var sequencePattern = regexp.MustCompile(`%0?[0-9]*d|#+`)

// Probe only routes local paths and explicit image sequences such as
// shot.%04d.exr or shot.####.dpx. It neither opens media nor launches code.
func (r *DecoderRegistry) Probe(mediaPath string) (DecoderDescriptor, bool) {
	if mediaPath == "" || strings.ContainsRune(mediaPath, '\x00') || strings.Contains(mediaPath, "://") {
		return DecoderDescriptor{}, false
	}
	base := filepath.Base(mediaPath)
	ext := filepath.Ext(base)
	r.mu.RLock()
	defer r.mu.RUnlock()
	d, ok := r.routes[decoderRoute{strings.ToLower(ext), sequencePattern.MatchString(strings.TrimSuffix(base, ext))}]
	d.Capabilities.Extensions = slices.Clone(d.Capabilities.Extensions)
	return d, ok
}
