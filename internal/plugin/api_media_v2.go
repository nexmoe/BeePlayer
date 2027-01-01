package plugin

import (
	"io/fs"
	"strings"
)

func validShader(root fs.FS, file string) bool {
	path := strings.TrimPrefix(file, "@plugin/")
	if !fs.ValidPath(path) || strings.ContainsAny(path, "\\:") {
		return false
	}
	st, e := fs.Stat(root, path)
	return e == nil && st.Mode().IsRegular()
}

func (i *PluginInstance) bindMedia(b bridge) {
	var playback, transcript, library, vfs, downloads, shaders, extman, agent hostMethod
	if i.opts.Playback != nil {
		playback = i.opts.Playback.Playback
	}
	if i.opts.Transcript != nil {
		transcript = i.opts.Transcript.Transcript
	}
	if i.opts.LibraryV2 != nil {
		library = i.opts.LibraryV2.Library
	}
	if i.opts.VFS != nil {
		vfs = i.opts.VFS.VFS
	}
	if i.opts.Downloads != nil {
		downloads = i.opts.Downloads.Download
	}
	if i.opts.Shaders != nil {
		shaders = i.opts.Shaders.Shader
	}
	if i.opts.ExtMan != nil {
		extman = i.opts.ExtMan.ExtMan
	}
	if i.opts.Agent != nil {
		agent = i.opts.Agent.Agent
	}
	i.bind(b, playback, "player", PermissionPlaybackRead, "snapshot getSnapshot list listPlayers subscribe onChange onSnapshot captureFrame")
	i.bind(b, playback, "player", PermissionPlaybackControl, "open play pause resume stop seek seekTo setSpeed control")
	i.bindStoreCast(b)
	i.bind(b, transcript, "transcript", PermissionTranscriptRead, "getCues getCurrentCue onCueChange onActiveCueChanged")
	i.bind(b, transcript, "transcript", PermissionTranscriptWrite, "registerProvider setTranslations setAnnotations clearAnnotations")
	i.bind(b, library, "library", PermissionLibraryRead, "query getDetail listCollections onProgress onWatched onScanFinished")
	i.bind(b, library, "library", PermissionLibraryWrite, "registerCollection")
	i.bind(b, library, "library", PermissionBeePlayerLibrary, "registerDetailSection")
	i.bind(b, vfs, "vfs", PermissionBeePlayerSource, "registerProvider registerMediaServerProvider registerSource registerConfigSchema login list stat resolveStream")
	i.bind(b, downloads, "downloads", PermissionDownloads, "query list onChange subscribe enqueue pause resume cancel")
	i.bind(b, shaders, "shaders", PermissionMPVShaders, "register enable disable setEnabled unregister")
	i.bind(b, extman, "extman", PermissionExtManCall, "call invoke")
	i.bind(b, agent, "agent", PermissionAgentExtend, "registerTool")
}
