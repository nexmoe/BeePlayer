beeplayer.stage.setTimelineSegments("intro", [{start:5,end:65,color:"#55dd88",label:"Opening",skipPrompt:"Skip"}]);
beeplayer.stage.setTimelineMarkers("intro", [{time:65,tooltip:"Start"}]);
beeplayer.stage.setHUD("top-right", {text:"Live"});
beeplayer.danmaku.setConfig({opacity:0.85});
beeplayer.danmaku.setVisible(true);
beeplayer.danmaku.push(Array.from({length:1000}, (_,i) => ({time:i*0.06,text:String(i)})));
globalThis.golden = "stage";
