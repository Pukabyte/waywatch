package sessions

import (
	"github.com/TaakoOfficial/waywatch/internal/providers"
	"testing"
)

func TestRetainedPausedOutputDoesNotReplaceRecordedReport(t *testing.T) {
	p := &Play{Output: &providers.StreamInfo{VideoCodec: "h264"}}
	s := providers.Session{State: providers.StatePaused, Output: &providers.StreamInfo{VideoCodec: "hevc"}, OutputLastReported: true}
	applySessionFields(p, s)
	if p.Output == nil || p.Output.VideoCodec != "h264" {
		t.Fatal("UI-only retained data replaced the recorded provider report")
	}
	s.OutputLastReported = false
	applySessionFields(p, s)
	if p.Output == nil || p.Output.VideoCodec != "hevc" {
		t.Fatal("new provider report was not recorded")
	}
	s.Output = nil
	applySessionFields(p, s)
	if p.Output != nil {
		t.Fatal("missing fresh output was not cleared")
	}
}
