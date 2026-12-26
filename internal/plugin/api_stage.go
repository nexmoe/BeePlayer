package plugin

func (i *PluginInstance) bindStage(b bridge) {
	var stage hostMethod
	if i.opts.Stage != nil {
		stage = i.opts.Stage.Stage
	}
	i.bind(b, stage, "stage", PermissionUISlots, "setTimelineSegments clearTimelineSegments setTimelineMarkers clearTimelineMarkers setHUD clearHUD")
	i.bind(b, stage, "danmaku", PermissionBeePlayerDanmaku, "push setConfig setVisible")
}
