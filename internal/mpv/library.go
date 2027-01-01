package mpv

import (
	"fmt"
	"unsafe"

	"github.com/ebitengine/purego"
)

// Format identifies the representation used by libmpv for a property or node.
type Format int32

const (
	FormatNone Format = iota
	FormatString
	FormatOSDString
	FormatFlag
	FormatInt64
	FormatDouble
	FormatNode
	FormatNodeArray
	FormatNodeMap
	FormatByteArray
)

// Node is the 64-bit ABI representation of mpv_node. Data is the union payload.
type Node struct {
	Data   uint64
	Format Format
	_      uint32
}

// NodeList is the 64-bit ABI representation of mpv_node_list.
type NodeList struct {
	Num    int32
	_      uint32
	Values *Node
	Keys   **byte
}

// ByteArray is the ABI representation of mpv_byte_array.
type ByteArray struct {
	Data *byte
	Size uintptr
}

// RenderParam represents one element of a zero-terminated mpv_render_param array.
type RenderParam struct {
	Type int32
	_    uint32
	Data unsafe.Pointer
}

// RawEvent is valid only until the next call to WaitEvent.
type RawEvent struct {
	ID            int32
	Error         int32
	ReplyUserdata uint64
	Data          unsafe.Pointer
}

// Library is a loaded libmpv. Function pointers stay valid for the lifetime of
// the process; the library is deliberately never unloaded while handles exist.
type Library struct {
	MacVKEmbedding                                  bool
	ClientAPIVersion                                func() uint64
	ErrorString                                     func(int32) *byte
	Create                                          func() uintptr
	Initialize                                      func(uintptr) int32
	TerminateDestroy                                func(uintptr)
	SetOptionString                                 func(uintptr, string, string) int32
	SetProperty                                     func(uintptr, string, Format, unsafe.Pointer) int32
	SetPropertyString                               func(uintptr, string, string) int32
	SetPropertyAsync                                func(uintptr, uint64, string, Format, unsafe.Pointer) int32
	GetProperty                                     func(uintptr, string, Format, unsafe.Pointer) int32
	GetPropertyString                               func(uintptr, string) uintptr
	Free                                            func(uintptr)
	FreeNodeContents                                func(*Node)
	ObserveProperty                                 func(uintptr, uint64, string, Format) int32
	UnobserveProperty                               func(uintptr, uint64) int32
	Command                                         func(uintptr, uintptr) int32
	CommandString                                   func(uintptr, string) int32
	CommandAsync                                    func(uintptr, uint64, uintptr) int32
	WaitEvent                                       func(uintptr, float64) *RawEvent
	Wakeup                                          func(uintptr)
	RequestLogMessages                              func(uintptr, string) int32
	HookAdd                                         func(uintptr, uint64, string, int32) int32
	HookContinue                                    func(uintptr, uint64) int32
	RenderContextCreate                             func(*uintptr, uintptr, *RenderParam) int32
	RenderContextSetUpdateCallback                  func(uintptr, uintptr, uintptr)
	renderUpdate, render, reportSwap                uintptr
	getPropFn, setPropFn, setPropStrFn              uintptr
	freeFn, freeNodeFn, cmdFn, cmdAsyncFn, wakeupFn uintptr
	RenderContextFree                               func(uintptr)
}

func bindLibrary(resolve func(string) (uintptr, error)) (*Library, error) {
	l := new(Library)
	marker, _ := resolve("beeplayer_macvk_wid_v1")
	l.MacVKEmbedding = marker != 0
	entries := []struct {
		name string
		fn   any
	}{
		{"mpv_client_api_version", &l.ClientAPIVersion}, {"mpv_error_string", &l.ErrorString}, {"mpv_create", &l.Create},
		{"mpv_initialize", &l.Initialize}, {"mpv_terminate_destroy", &l.TerminateDestroy}, {"mpv_set_option_string", &l.SetOptionString},
		{"mpv_set_property", &l.SetProperty}, {"mpv_set_property_string", &l.SetPropertyString}, {"mpv_set_property_async", &l.SetPropertyAsync},
		{"mpv_get_property", &l.GetProperty}, {"mpv_get_property_string", &l.GetPropertyString}, {"mpv_free", &l.Free},
		{"mpv_free_node_contents", &l.FreeNodeContents}, {"mpv_observe_property", &l.ObserveProperty}, {"mpv_unobserve_property", &l.UnobserveProperty},
		{"mpv_command", &l.Command}, {"mpv_command_string", &l.CommandString}, {"mpv_command_async", &l.CommandAsync},
		{"mpv_wait_event", &l.WaitEvent}, {"mpv_wakeup", &l.Wakeup}, {"mpv_request_log_messages", &l.RequestLogMessages},
		{"mpv_hook_add", &l.HookAdd}, {"mpv_hook_continue", &l.HookContinue}, {"mpv_render_context_create", &l.RenderContextCreate},
		{"mpv_render_context_set_update_callback", &l.RenderContextSetUpdateCallback}, {"mpv_render_context_free", &l.RenderContextFree},
	}
	for _, e := range entries {
		p, err := resolve(e.name)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", e.name, err)
		}
		purego.RegisterFunc(e.fn, p)
	}
	for _, symbol := range []struct {
		name string
		addr *uintptr
	}{
		{"mpv_render_context_update", &l.renderUpdate},
		{"mpv_render_context_render", &l.render},
		{"mpv_render_context_report_swap", &l.reportSwap},
		{"mpv_get_property", &l.getPropFn},
		{"mpv_set_property", &l.setPropFn},
		{"mpv_set_property_string", &l.setPropStrFn},
		{"mpv_free", &l.freeFn},
		{"mpv_free_node_contents", &l.freeNodeFn},
		{"mpv_command", &l.cmdFn},
		{"mpv_command_async", &l.cmdAsyncFn},
		{"mpv_wakeup", &l.wakeupFn},
	} {
		p, err := resolve(symbol.name)
		if err != nil {
			return nil, fmt.Errorf("resolve %s: %w", symbol.name, err)
		}
		*symbol.addr = p
	}
	return l, nil
}

// ProbeOptions validates options against this build without initializing a
// player or creating a window.
func (l *Library) ProbeOptions(options map[string]string) error {
	handle := l.Create()
	if handle == 0 {
		return fmt.Errorf("create libmpv probe")
	}
	defer l.TerminateDestroy(handle)
	for name, value := range options {
		if rc := l.SetOptionString(handle, name, value); rc < 0 {
			return fmt.Errorf("probe %s=%s: %s", name, value, readCString(l.ErrorString(rc)))
		}
	}
	return nil
}
