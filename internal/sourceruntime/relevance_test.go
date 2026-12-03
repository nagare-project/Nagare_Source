package sourceruntime

import (
	"testing"

	"github.com/nagare-project/Nagare_Source/internal/btindex"
)

func TestRelevanceMatcherDropsUnrelatedSequelsAndKeepsTrueReleases(t *testing.T) {
	reZeroTitles := []string{
		"Re:Zero kara Hajimeru Isekai Seikatsu 4th Season",
		"Re:ゼロから始める異世界生活 4th season",
		"Re:ZERO -Starting Life in Another World- Season 4",
		"Re：从零开始的异世界生活 第四季 丧失篇",
		"Re：從零開始的異世界生活 4",
	}
	matcher := newRelevanceMatcher(reZeroTitles)

	keep := []string{
		"[LoliHouse] Re：从零开始的异世界生活 第四季 / Re Zero kara Hajimeru Isekai Seikatsu S4 - 01 [1080p]",
		"【喵萌奶茶屋】Re：從零開始的異世界生活 第四季 02 [1080p]",
		"[SubsPlease] Re Zero kara Hajimeru Isekai Seikatsu - 67 (1080p).mkv",
		"[ANi] Re:ゼロから始める異世界生活 - 03 [1080P]",
	}
	for _, title := range keep {
		if !matcher.matches(title) {
			t.Errorf("expected relevant release to match: %s", title)
		}
	}

	drop := []string{
		"[国漫] 一念永恒 第4季 - 12 [1080p]",
		"[字幕组] 关于我转生变成史莱姆这档事 第四季 - 01",
		"[SubsPlease] Boku no Hero Academia 4th Season - 05 (1080p)",
		"[VCB-Studio] 文豪野犬 第四季 [01-13]",
	}
	for _, title := range drop {
		if matcher.matches(title) {
			t.Errorf("expected unrelated sequel release to be dropped: %s", title)
		}
	}
}

func TestRelevanceMatcherKeepsTraditionalChineseAndNumberedTitles(t *testing.T) {
	frieren := newRelevanceMatcher([]string{"葬送的芙莉莲 第二季", "Sousou no Frieren 2nd Season"})
	if !frieren.matches("[北宇治字幕组] 葬送的芙莉蓮 - 01 [1080p]") {
		t.Error("traditional Chinese title should match simplified core")
	}
	mob := newRelevanceMatcher([]string{"Mob Psycho 100 III"})
	if !mob.matches("[SubsPlease] Mob Psycho 100 - 01 (1080p)") {
		t.Error("Mob Psycho 100 should keep 100 in core")
	}
	if mob.matches("[SubsPlease] Psycho-Pass - 01 (1080p)") {
		t.Error("Psycho-Pass must not match Mob Psycho 100")
	}
	eightySix := newRelevanceMatcher([]string{"86", "86―エイティシックス―"})
	if !eightySix.matches("[SubsPlease] 86 - 01 (1080p)") {
		t.Error("numeric title 86 must not be stripped to empty core")
	}
}

func TestRelevanceMatcherInactivePassesAllRecordsThrough(t *testing.T) {
	matcher := newRelevanceMatcher([]string{"Season 2", "  "})
	if matcher.active() {
		t.Fatal("marker-only titles must not activate relevance matcher")
	}
	records := []btindex.Record{{Title: "Anything"}}
	if got := matcher.filterRecords(records); len(got) != 1 {
		t.Fatalf("inactive matcher dropped records: %+v", got)
	}
}
