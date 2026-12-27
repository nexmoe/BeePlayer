package diagnostics

import (
 "encoding/json"
 "math"
 "strings"
 "testing"
 "time"

 "github.com/nexmoe/BeePlayer/internal/logger"
)

func TestUserFrameStats(t *testing.T) {
 t.Run("user sees rolling percentiles and lifetime counts without per-frame allocations",func(t *testing.T){
  // Given an early stall and one full window of newer frames.
  p:=NewFramePacer()
  p.Record(time.Second)
  for i:=1;i<=256;i++ {p.Record(time.Duration(i)*time.Millisecond)}
  // When collecting a report after the buffer wraps.
  s:=p.Snapshot()
  // Then percentiles use only recent frames while the maximum survives.
  if s.TotalFrames!=257 || s.SlowFrames!=241 || s.JankFrames!=224 || s.SevereStalls!=157 || s.P50!=128*time.Millisecond || s.P95!=244*time.Millisecond || s.P99!=254*time.Millisecond || s.Max!=time.Second {t.Fatalf("%+v",s)}
  if n:=testing.AllocsPerRun(1000,func(){p.Record(time.Millisecond)});n!=0 {t.Fatalf("%v allocations per frame",n)}
 })
}

func TestUserPlaybackHealth(t *testing.T) {
 t.Run("user can distinguish decoder drops, drift, buffering, and software fallback",func(t *testing.T){
  // Given one playback session with hardware decoding requested.
  logs:=logger.Default()
  start:=len(logs.Entries())
  h:=NewPlaybackHealthTracker(3)
  now:=time.Now()
  sample:=PlaybackSample{HWDec:"auto",HWDecCurrent:"videotoolbox",VideoCodec:"hevc",DroppedFrames:500}
  h.Observe(now,sample)
  // When old counters reset and a new burst coincides with a decoder change.
  sample.DroppedFrames=0
  sample.AVSync=-.09
  sample.HWDecCurrent="no"
  h.Observe(now.Add(time.Second),sample)
  if len(logs.Entries())!=start {t.Fatal("warned on reset or transient drift")}
  for i:=2;i<=6;i++ {
   sample.DecoderDroppedFrames++
   sample.VODelayedFrames++
   sample.PausedForCache=i>=5
   h.Observe(now.Add(time.Duration(i)*time.Second),sample)
  }
  // Then each event is attributed once to this player.
  events:=map[string]int{}
  for _,e:=range logs.Entries()[start:]{
   if e.Level!=logger.LevelWarning || !strings.Contains(e.Message,"player=3"){t.Fatal(e)}
   events[strings.Fields(e.Message)[0]]++
  }
  for _,name:=range []string{"drop_burst","avsync_drift","rebuffer","hwdec_fallback"}{if events["event=playback."+name]!=1{t.Fatal(events)}}
  sample.EstimatedFPS=math.NaN()
  h.Observe(now.Add(20*time.Second),sample)
  if _,err:=json.Marshal(h.Snapshot());err!=nil{t.Fatal(err)}
 })
}
