package vfs

// Branded providers retain their own kind across saves and registry restores.
const (
	Source123Pan      SourceKind = "123pan"
	SourcePikPak      SourceKind = "pikpak"
	SourceJianguoyun  SourceKind = "jianguoyun"
	SourceNextcloud   SourceKind = "nextcloud"
	SourceKoofr       SourceKind = "koofr"
	SourceInfiniCloud SourceKind = "infinicloud"
	SourceYandexDisk  SourceKind = "yandexdisk"
	SourcePCloud      SourceKind = "pcloud"
	SourceNetflix     SourceKind = "netflix"
	SourceAppleTV     SourceKind = "apple-tv"
	SourceDisneyPlus  SourceKind = "disney-plus"
)

func (k SourceKind) IsWebDAVDrive() bool {
	switch k {
	case Source123Pan, SourcePikPak, SourceJianguoyun, SourceNextcloud, SourceKoofr, SourceInfiniCloud, SourceYandexDisk, SourcePCloud:
		return true
	}
	return false
}

func (k SourceKind) IsStreaming() bool {
	return k == SourceNetflix || k == SourceAppleTV || k == SourceDisneyPlus
}

func (k SourceKind) StreamingName() string {
	switch k {
	case SourceNetflix:
		return "Netflix"
	case SourceAppleTV:
		return "Apple TV"
	case SourceDisneyPlus:
		return "Disney+"
	}
	return ""
}
