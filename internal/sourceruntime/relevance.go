package sourceruntime

import (
	"regexp"
	"strings"
	"unicode"

	"github.com/nagare-project/Nagare_Source/internal/btindex"
	"golang.org/x/text/unicode/norm"
)

// relevanceThresholdPct 是关键词搜索结果保留的核心单元命中比例阈值（与 animego 保持一致）：
// 拉丁词按整词、CJK 按相邻双字 bigram 计，剥离季数/part/篇名后至少命中 60% 才保留。
const relevanceThresholdPct = 60

var coreStripPatterns = []*regexp.Regexp{
	// 第四季 / 第2期 / 第3部分 / 第2クール / 第4シリーズ
	regexp.MustCompile(`第\s*[0-9一二三四五六七八九十百]+\s*(?:季|期|部分|部|クール|シリーズ|章)`),
	// 4th season / 2nd cour / 3rd part
	regexp.MustCompile(`\b[0-9]+(?:st|nd|rd|th)\s*(?:season|cour|part)\b`),
	// season 4 / part 2 / cour 2 / final season
	regexp.MustCompile(`\b(?:season|part|cour)\s*(?:[0-9]+|viii|vii|vi|iv|v|iii|ii|i|ix|x)\b`),
	regexp.MustCompile(`\bfinal\s+season\b`),
	// シーズン2
	regexp.MustCompile(`シーズン\s*[0-9]+`),
	// S2 / s04
	regexp.MustCompile(`\bs[0-9]{1,2}\b`),
	// 结尾篇名：如「第四季 丧失篇」「刀鍛冶の里編」
	regexp.MustCompile(`\s\S{1,12}[篇編编]\s*$`),
}

var trailingOrdinalPatterns = []*regexp.Regexp{
	regexp.MustCompile(`\s+(?:[0-9]{1,2}|ii|iii|iv|vi|vii|viii|ix)\s*$`),
	regexp.MustCompile(`([\p{Han}\p{Hiragana}\p{Katakana}])(?:ii|iii|iv|vi|vii|viii|ix)\s*$`),
}

type titleCore struct {
	words   []string
	bigrams []string
}

func (c titleCore) size() int { return len(c.words) + len(c.bigrams) }

type relevanceMatcher struct {
	cores []titleCore
}

func newRelevanceMatcher(titles []string) relevanceMatcher {
	cores := make([]titleCore, 0, len(titles))
	for _, title := range titles {
		if core := coreOf(title); core.size() > 0 {
			cores = append(cores, core)
		}
	}
	return relevanceMatcher{cores: cores}
}

func (m relevanceMatcher) active() bool { return len(m.cores) > 0 }

func (m relevanceMatcher) matches(title string) bool {
	h := unitsOf(foldTitle(title))
	words := make(map[string]struct{}, len(h.words))
	for _, w := range h.words {
		words[w] = struct{}{}
	}
	cjk := strings.Join(h.segments, "\x00")

	for _, c := range m.cores {
		hit := 0
		for _, w := range c.words {
			if _, ok := words[w]; ok {
				hit++
			}
		}
		for _, b := range c.bigrams {
			if strings.Contains(cjk, b) {
				hit++
			}
		}
		if hit*100 >= relevanceThresholdPct*c.size() {
			return true
		}
	}
	return false
}

func (m relevanceMatcher) filterRecords(records []btindex.Record) []btindex.Record {
	if !m.active() || len(records) == 0 {
		return records
	}
	out := make([]btindex.Record, 0, len(records))
	for _, record := range records {
		if m.matches(record.Title) {
			out = append(out, record)
		}
	}
	return out
}

func foldTitle(s string) string {
	s = strings.ToLower(norm.NFKC.String(s))
	return strings.NewReplacer("'", "", "’", "", "‘", "", "`", "").Replace(s)
}

func coreOf(title string) titleCore {
	s := foldTitle(title)
	for _, re := range coreStripPatterns {
		s = re.ReplaceAllString(s, " ")
	}
	s = strings.TrimSpace(s)
	s = trailingOrdinalPatterns[0].ReplaceAllString(s, "")
	s = trailingOrdinalPatterns[1].ReplaceAllString(s, "$1")

	u := unitsOf(s)
	return titleCore{words: dedupeStrings(u.words), bigrams: dedupeStrings(cjkBigrams(u.segments))}
}

type titleUnits struct {
	words    []string
	segments []string
}

func unitsOf(folded string) titleUnits {
	var (
		out        titleUnits
		word, cjkB strings.Builder
	)
	flush := func() {
		if word.Len() > 0 {
			out.words = append(out.words, word.String())
			word.Reset()
		}
		if cjkB.Len() > 0 {
			out.segments = append(out.segments, cjkB.String())
			cjkB.Reset()
		}
	}
	for _, r := range folded {
		switch {
		case isCJK(r):
			if word.Len() > 0 {
				flush()
			}
			cjkB.WriteRune(r)
		case r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)):
			if cjkB.Len() > 0 {
				flush()
			}
			word.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func isCJK(r rune) bool {
	return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || r == 'ー' || r == '々'
}

func cjkBigrams(segments []string) []string {
	out := make([]string, 0, len(segments)*4)
	for _, seg := range segments {
		rs := []rune(seg)
		if len(rs) == 1 {
			out = append(out, seg)
			continue
		}
		for i := 0; i+1 < len(rs); i++ {
			out = append(out, string(rs[i:i+2]))
		}
	}
	return out
}

func dedupeStrings(ss []string) []string {
	seen := make(map[string]struct{}, len(ss))
	out := make([]string, 0, len(ss))
	for _, s := range ss {
		if _, ok := seen[s]; ok {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}
