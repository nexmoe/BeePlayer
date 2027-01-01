//go:build darwin && !ios

package gamepad

import (
	"runtime"
	"strconv"
	"sync"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

type gcButton struct {
	selector objc.SEL
	action   Action
	optional bool
}

type gcAPI struct {
	controller, pool                                objc.ID
	newPool, drain, controllers, count, objectAt    objc.SEL
	vendor, category, utf8, responds                objc.SEL
	extended, micro, dpad, thumbstick, xAxis, yAxis objc.SEL
	value, pressed, up, down, left, right           objc.SEL
	floatValue                                      func(objc.ID, objc.SEL) float32
	boolValue                                       func(objc.ID, objc.SEL) bool
	buttons, microButtons                           []gcButton
}

var loadGameController = sync.OnceValue(func() (api *gcAPI) {
	defer func() {
		if recover() != nil {
			api = nil
		}
	}()
	_, err := purego.Dlopen("/System/Library/Frameworks/GameController.framework/GameController", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	controller := objc.ID(objc.GetClass("GCController"))
	pool := objc.ID(objc.GetClass("NSAutoreleasePool"))
	if controller == 0 || pool == 0 {
		return nil
	}
	obj, err := purego.Dlopen("/usr/lib/libobjc.A.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return nil
	}
	sel := objc.RegisterName
	api = &gcAPI{
		controller: controller, pool: pool,
		newPool: sel("new"), drain: sel("drain"),
		controllers: sel("controllers"), count: sel("count"), objectAt: sel("objectAtIndex:"),
		vendor: sel("vendorName"), category: sel("productCategory"), utf8: sel("UTF8String"),
		responds: sel("respondsToSelector:"),
		extended: sel("extendedGamepad"), micro: sel("microGamepad"),
		dpad: sel("dpad"), thumbstick: sel("leftThumbstick"), xAxis: sel("xAxis"), yAxis: sel("yAxis"),
		value: sel("value"), pressed: sel("isPressed"),
		up: sel("up"), down: sel("down"), left: sel("left"), right: sel("right"),
		buttons: []gcButton{
			{sel("buttonA"), ActionConfirm, false}, {sel("buttonB"), ActionBack, false},
			{sel("leftShoulder"), ActionPrevTab, false}, {sel("rightShoulder"), ActionNextTab, false},
			{sel("leftTrigger"), ActionSeekBack, false}, {sel("rightTrigger"), ActionSeekForward, false},
			{sel("buttonX"), ActionSubtitle, false}, {sel("buttonY"), ActionAudio, false},
			{sel("buttonMenu"), ActionMenu, true}, {sel("buttonOptions"), ActionMenu, true},
		},
		microButtons: []gcButton{
			{sel("buttonA"), ActionConfirm, false}, {sel("buttonX"), ActionBack, false},
			{sel("buttonMenu"), ActionMenu, true},
		},
	}
	purego.RegisterLibFunc(&api.floatValue, obj, "objc_msgSend")
	purego.RegisterLibFunc(&api.boolValue, obj, "objc_msgSend")
	return api
})

func newPoller() poller {
	if api := loadGameController(); api != nil {
		return api
	}
	return inactivePoller{}
}

func (*gcAPI) close() {}

func (a *gcAPI) poll() []controllerSample {
	// Autoreleased controller snapshots belong to the current native thread.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pool := a.pool.Send(a.newPool)
	defer pool.Send(a.drain)

	controllers := a.controller.Send(a.controllers)
	count := controllers.Send(a.count)
	samples := make([]controllerSample, 0, count)
	for index := objc.ID(0); index < count; index++ {
		controller := controllers.Send(a.objectAt, index)
		name := a.stringProperty(controller, a.vendor)
		category := a.stringProperty(controller, a.category)
		kind := classifyController(name + " " + category)
		profile := controller.Send(a.extended)
		buttons := a.buttons
		switchLayout := profile != 0 && kind == DeviceSwitch
		var state controls
		if profile != 0 {
			stick := profile.Send(a.thumbstick)
			state.x = float64(a.floatValue(stick.Send(a.xAxis), a.value))
			state.y = -float64(a.floatValue(stick.Send(a.yAxis), a.value))
		} else if objc.Send[bool](controller, a.responds, a.micro) {
			profile = controller.Send(a.micro)
			buttons = a.microButtons
		}
		if profile == 0 {
			continue
		}
		for _, button := range buttons {
			if button.optional && !objc.Send[bool](profile, a.responds, button.selector) {
				continue
			}
			if a.boolValue(profile.Send(button.selector), a.pressed) {
				action := button.action
				if switchLayout {
					action = switchFaceAction(action)
				}
				state.buttons |= actionBit(action)
			}
		}
		pad := profile.Send(a.dpad)
		if a.boolValue(pad.Send(a.up), a.pressed) {
			state.buttons |= actionBit(ActionUp)
		}
		if a.boolValue(pad.Send(a.down), a.pressed) {
			state.buttons |= actionBit(ActionDown)
		}
		if a.boolValue(pad.Send(a.left), a.pressed) {
			state.buttons |= actionBit(ActionLeft)
		}
		if a.boolValue(pad.Send(a.right), a.pressed) {
			state.buttons |= actionBit(ActionRight)
		}

		if name == "" {
			name = category
		}
		if name == "" {
			name = "Game Controller"
		}
		samples = append(samples, controllerSample{
			info:  ControllerInfo{ID: strconv.FormatUint(uint64(controller), 16), Name: name, Kind: kind},
			state: state,
		})
	}
	return samples
}

func switchFaceAction(action Action) Action {
	// GameController's extended profile names the four face buttons by
	// position. Nintendo labels A/B and X/Y in the opposite positions.
	switch action {
	case ActionConfirm:
		return ActionBack
	case ActionBack:
		return ActionConfirm
	case ActionSubtitle:
		return ActionAudio
	case ActionAudio:
		return ActionSubtitle
	default:
		return action
	}
}

func (a *gcAPI) stringProperty(object objc.ID, property objc.SEL) string {
	if !objc.Send[bool](object, a.responds, property) {
		return ""
	}
	value := object.Send(property)
	if value == 0 {
		return ""
	}
	return objc.Send[string](value, a.utf8)
}
