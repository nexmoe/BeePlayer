package ffmpeg

import (
	"context"
	"errors"
	"reflect"
	"testing"
)

func TestReviewProbePrimaryStream(t *testing.T) {
	result, err := parseReviewProbeJSON([]byte(`{
		"format":{"tags":{
			"TIMECODE":"00:00:00:00","reel_name":"A001","com.apple.quicktime.make":"Apple",
			"com.apple.quicktime.model":"iPhone","com.apple.proapps.image.log":"Apple Log",
			"encoder":"camera","title":"ignore"
		}},
		"streams":[
			{"index":0,"codec_type":"video","codec_name":"mjpeg","disposition":{"attached_pic":1,"default":1}},
			{"index":1,"codec_type":"video","codec_name":"h264","avg_frame_rate":"25/1"},
			{"index":2,"codec_type":"video","codec_name":"hevc","profile":"Main 10",
			 "disposition":{"default":1},"avg_frame_rate":"30000/1001","r_frame_rate":"60/1",
			 "pix_fmt":"yuv420p10le","bits_per_raw_sample":"10","color_primaries":"bt2020",
			 "color_transfer":"smpte2084","color_space":"bt2020nc","color_range":"tv",
			 "tags":{"timecode":"01:02:03;04","REEL_NAME":"A002","handler_name":"VideoHandler"},
			 "side_data_list":[
				{"side_data_type":"Mastering display metadata","max_luminance":"10000000/10000"},
				{"side_data_type":"Content light level metadata","max_content":1000},
				{"side_data_type":"DOVI configuration record","dv_profile":8,"dv_level":6}
			 ]},
			{"index":3,"codec_type":"audio","codec_name":"pcm_s24le","channels":8,"channel_layout":"7.1","sample_rate":"48000"},
			{"index":4,"codec_type":"audio","codec_name":"aac","channels":2,"channel_layout":"stereo","sample_rate":44100},
			{"index":5,"codec_type":"data","codec_tag_string":"tmcd","tags":{"timecode":"02:00:00;00"}}
		]}`))
	if err != nil {
		t.Fatal(err)
	}
	if result.Timecode != "01:02:03;04" || !result.DropFrame || result.ReelName != "A002" ||
		result.ContainerTimecode != "00:00:00:00" || result.ContainerReelName != "A001" ||
		result.StreamTimecodes[5] != "02:00:00;00" || result.StreamReelNames[2] != "A002" ||
		result.FPSNum != 30000 || result.FPSDen != 1001 {
		t.Fatalf("timing %+v", result)
	}
	if result.CodecName != "hevc" || result.Profile != "Main 10" || result.PixFmt != "yuv420p10le" ||
		result.BitDepth != 10 || result.ChromaSubsampling != "4:2:0" ||
		result.ColorPrimaries != "bt2020" || result.ColorTransfer != "smpte2084" ||
		result.ColorSpace != "bt2020nc" || result.ColorRange != "tv" ||
		result.HDRFormat != "Dolby Vision" || result.DoviProfile != 8 ||
		len(result.SideData) != 3 || result.SideData[0]["max_luminance"] != "10000000/10000" ||
		result.SideData[1]["max_content"] != float64(1000) {
		t.Fatalf("picture %+v", result)
	}
	if result.CameraMake != "Apple" || result.CameraModel != "iPhone" ||
		result.CameraMetadata["com.apple.proapps.image.log"] != "Apple Log" ||
		result.CameraMetadata["encoder"] != "camera" || result.CameraMetadata["handler_name"] != "VideoHandler" ||
		result.CameraMetadata["title"] != "" {
		t.Fatalf("camera %+v", result)
	}
	want := []ReviewAudioStream{{3, "pcm_s24le", 8, "7.1", 48000}, {4, "aac", 2, "stereo", 44100}}
	if !reflect.DeepEqual(result.AudioStreams, want) {
		t.Fatalf("audio %+v", result.AudioStreams)
	}
}

func TestReviewProbeTrackFallbacks(t *testing.T) {
	got, err := parseReviewProbeJSON([]byte(`{
		"format":{"tags":{"timecode":"00:00:00;00","com.dji.info":"x","com.canon.foo":"y"}},
		"streams":[
			{"codec_type":"video","avg_frame_rate":"0/0","r_frame_rate":"60000/1001",
			 "pix_fmt":"yuv422p16le","bits_per_raw_sample":12,"color_transfer":"arib-std-b67",
			 "tags":{"com.sony.professional.metadata":"S-Log3","make":"Sony","model":"FX3"}},
			{"index":1,"codec_type":"data","codec_tag_string":"tmcd","tags":{"timecode":"10:20:30:04","reel_name":"B001"}}
		]}`))
	if err != nil {
		t.Fatal(err)
	}
	if got.Timecode != "10:20:30:04" || got.DropFrame || got.ReelName != "B001" ||
		got.FPSNum != 60000 || got.FPSDen != 1001 || got.BitDepth != 12 || got.ChromaSubsampling != "4:2:2" ||
		got.HDRFormat != "HLG" || got.CameraMake != "Sony" || got.CameraModel != "FX3" ||
		got.CameraMetadata["com.sony.professional.metadata"] != "S-Log3" || got.CameraMetadata["com.canon.foo"] != "y" ||
		got.CameraMetadata["com.dji.info"] != "x" {
		t.Fatal(got)
	}
	got, err = parseReviewProbeJSON([]byte(`{"format":{"tags":{"material_package_timecode":"00:01:00;02"}},
		"streams":[{"codec_type":"audio","channels":4,"sample_rate":"N/A"}]}`))
	if err != nil || got.Timecode != "00:01:00;02" || !got.DropFrame || got.FPSDen != 0 || got.AudioStreams[0].Channels != 4 || got.AudioStreams[0].SampleRate != 0 {
		t.Fatal(got, err)
	}
}

func TestReviewProbePixelFormats(t *testing.T) {
	for _, tc := range []struct {
		format string
		depth  int
		chroma string
	}{
		{"yuv420p", 8, "4:2:0"}, {"yuvj422p", 8, "4:2:2"}, {"yuv444p10le", 10, "4:4:4"},
		{"yuva444p12be", 12, "4:4:4"}, {"gbrp16le", 16, "4:4:4"}, {"rgb48be", 16, "4:4:4"},
		{"nv12", 8, "4:2:0"}, {"p010le", 10, "4:2:0"}, {"p210le", 10, "4:2:2"}, {"p416le", 16, "4:4:4"},
		{"gray16le", 16, ""}, {"unknown", 0, ""},
	} {
		if d, c := reviewPixelFormat(tc.format); d != tc.depth || c != tc.chroma {
			t.Errorf("%s: depth %d chroma %s", tc.format, d, c)
		}
	}
}

func TestReviewProbeInvalidInput(t *testing.T) {
	for _, s := range []string{"null", "{}", "{", "[]", `{"streams":"bad"}`} {
		if _, err := parseReviewProbeJSON([]byte(s)); err == nil {
			t.Errorf("accepted %q", s)
		}
	}
	if n, d := reviewFrameRate("1/0", "-1/1", "N/A", "1/2/3"); n != 0 || d != 0 {
		t.Fatal(n, d)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c := NewController()
	if _, err := c.ProbeReviewMetadata(ctx, "a.mov"); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	for _, path := range []string{"", "file://example.com/a.mov"} {
		if _, err := c.ProbeReviewMetadata(t.Context(), path); err == nil {
			t.Errorf("accepted invalid media path %q", path)
		}
	}
}
