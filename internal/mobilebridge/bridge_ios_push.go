//go:build ios && cgo && beeplayer_push

package mobilebridge

import _ "github.com/egoist/mygo/plugins/push" // forwards silent APNs pushes to ApplicationEvent when signed with aps-environment
