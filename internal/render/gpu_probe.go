package render

import "strings"

func linuxGraphicalSession(x11, wayland string) bool { return x11 != "" || wayland != "" }

func softwareGLRenderer(name string) bool {
	name = strings.ToLower(name)
	return name == "" || strings.Contains(name, "llvmpipe") || strings.Contains(name, "softpipe") || strings.Contains(name, "swrast") || strings.Contains(name, "software") || strings.Contains(name, "swiftshader") || strings.Contains(name, "lavapipe")
}
