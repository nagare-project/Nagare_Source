package btcrawler

import "testing"

func TestParseFansub(t *testing.T) {
	cases := []struct {
		title string
		want  string
	}{
		{"[SubsPlease] Sousou no Frieren - 01 (1080p).mkv", "SubsPlease"},
		{"【喵萌奶茶屋】葬送的芙莉莲 - 01 [1080p]", "喵萌奶茶屋"},
		{"【悠哈璃羽字幕社】描绘直至生命尽头 06", "悠哈璃羽字幕社"},
		{"[1080p] Some Show - 01", ""},
		{"Show S02E10 1080p WEB H.264-VARYG (CR)", "VARYG"},
		{"Show.S04E01.1080p.WEBRiP.x265-KAF.mkv", "KAF"},
		{"Show - 05 1080p x264 AAC -Tsundere-Raws (CR)", "Tsundere-Raws"},
		{"Show S01E03 MULTi VOSTFR-Tinosoft (VF, FRENCH, VOSTFR)", "Tinosoft"},
		{"Show S01E03 1080p FLAC 2.0-StaFer [rartv]", "StaFer"},
		{"Show S01E01 1080p WEB-DL", ""},
		{"Show S01E01 1080p Blu-ray", ""},
		{"Re-Zero - 01", ""},
		{"Plain Title Without Group 01", ""},
	}
	for _, tc := range cases {
		if got := ParseFansub(tc.title); got != tc.want {
			t.Errorf("ParseFansub(%q) = %q, want %q", tc.title, got, tc.want)
		}
	}
}
