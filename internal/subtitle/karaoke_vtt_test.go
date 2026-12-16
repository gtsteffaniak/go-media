package subtitle

import (
	"strings"
	"testing"
)

// TestWebVTTKaraokeTimestamps pins ffmpeg 9.1's conversion of ASS karaoke
// overrides into inline WebVTT timestamps. The expected outputs are what
// "ffmpeg -i in.ass -map 0:s:0 -f webvtt -" (ffmpeg 9.1) writes for the same
// input.
func TestWebVTTKaraokeTimestamps(t *testing.T) {
	const head = "[Script Info]\nScriptType: v4.00+\n\n[Events]\nFormat: Layer, Start, End, Style, Name, MarginL, MarginR, MarginV, Effect, Text\n"
	cases := []struct {
		name, events, want string
	}{
		{
			"k K ko kf",
			"Dialogue: 0,0:00:01.00,0:00:04.00,Default,,0,0,0,,{\\k50}a {\\K75}b {\\ko25}c{\\kf100}d e\n",
			"WEBVTT\n\n00:01.000 --> 00:04.000\na <00:01.500>b <00:02.250>c<00:02.500>d e<00:03.500>\n",
		},
		{
			"hour prefix and zero duration",
			"Dialogue: 0,1:00:00.00,1:00:03.00,Default,,0,0,0,,{\\kf100}p{\\kf0}q{\\kf100}r\n",
			"WEBVTT\n\n01:00:00.000 --> 01:00:03.000\np<01:00:01.000>qr<01:00:02.000>\n",
		},
		{
			"negative durations wrap like %u",
			"Dialogue: 0,0:00:01.00,0:00:04.00,Default,,0,0,0,,{\\k-50}a {\\K75}b {\\ko25}c{\\kf100}d e\n" +
				"Dialogue: 0,1:00:00.00,1:00:03.00,Default,,0,0,0,,{\\kf-100}p{\\kf0}q{\\kf100}r\n",
			"WEBVTT\n\n00:01.000 --> 00:04.000\na b cd e\n\n01:00:00.000 --> 01:00:03.000\npqr\n",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseASS(strings.NewReader(head + tc.events))
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q\nwant %q", got, tc.want)
			}
		})
	}
}
