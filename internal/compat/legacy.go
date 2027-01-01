// Package compat holds the identifiers used by older BeePlayer data and integrations.
package compat

const (
	LegacyNamespace          = "i\x69na"
	legacyProductCode        = "I\x49NA"
	LegacyBindingPrefix      = "#@" + LegacyNamespace
	LegacyAppCommandParam    = "is" + legacyProductCode
	LegacyDefaultProfile     = legacyProductCode + " Default"
	LegacySubtitlePreference = "subAutoLoad" + legacyProductCode
	LegacyPluginToggle       = LegacyNamespace + "EnablePluginSystem"
	LegacyBundleExtension    = "." + LegacyNamespace + "plugin"
	LegacyArchiveExtension   = "." + LegacyNamespace + "plgz"
)
