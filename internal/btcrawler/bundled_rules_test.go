package btcrawler_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/nagare-project/Nagare_Source/internal/btcrawler"
	"github.com/nagare-project/Nagare_Source/internal/repository"
)

func loadBundledRule(t *testing.T, id string) map[string]any {
	t.Helper()
	value, err := repository.LoadDocument(filepath.Join("..", "..", "sources", "bt", id+".yaml"))
	if err != nil {
		t.Fatal(err)
	}
	return value.(map[string]any)
}

// Anime Garden 的条目只要有标题和磁力就该留下：没有字幕组、没有体积或时间的发布此前被整条丢掉；
// 中文括号 【组名】 也能识别成字幕组；体积按字节解释（2026-10-09 实测接口给的是字节）。
func TestGardenRuleKeepsReleasesWithoutOptionalFields(t *testing.T) {
	response := `{"status":"OK","resources":[
		{"title":"【悠哈璃羽字幕社】描绘直至生命尽头 06","magnet":"magnet:?xt=urn:btih:67YRWF5ZLMADCPW63XVQ2LBAK7ATGCPJ"},
		{"title":"描绘直至生命尽头 07 1080p","magnet":"magnet:?xt=urn:btih:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"},
		{"title":"[LoliHouse] Kore Kaite Shine - 06 [1080p]","magnet":"magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567",
		 "provider":"dmhy","size":564762624,"createdAt":"2026-08-11T22:07:00.000Z","fansub":{"name":"LoliHouse"}}
	]}`
	result, err := btcrawler.Crawl(context.Background(), loadBundledRule(t, "garden"),
		btcrawler.Query{Title: "描绘直至生命尽头", Page: 1, Unfiltered: true},
		btcrawler.StaticFetcher{Response: btcrawler.Response{Body: []byte(response)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Records) != 3 {
		t.Fatalf("releases without optional fields were dropped: %+v diagnostics=%+v", result.Records, result.Diagnostics)
	}
	foundCJKGroup := false
	for _, record := range result.Records {
		if record.Fansub == "LoliHouse" && (record.SizeBytes == nil || *record.SizeBytes != 564762624) {
			t.Fatalf("garden size must be read as bytes: %+v", record)
		}
		if record.Fansub == "悠哈璃羽字幕社" {
			foundCJKGroup = true
			if record.SizeBytes != nil || record.PublishedAt != "" {
				t.Fatalf("missing optional fields must stay absent: %+v", record)
			}
		}
		if record.Fansub == "" && (record.SizeBytes != nil || record.PublishedAt != "") {
			t.Fatalf("missing optional fields must stay absent: %+v", record)
		}
	}
	if !foundCJKGroup {
		t.Fatalf("CJK bracket fansub was not parsed: %+v", result.Records)
	}
}

func TestDmhyRuleDropsPlaceholderOneByteSize(t *testing.T) {
	response := `<?xml version="1.0"?><rss version="2.0"><channel><item>
		<title>【喵萌奶茶屋】葬送的芙莉莲 - 01</title>
		<enclosure url="magnet:?xt=urn:btih:0123456789abcdef0123456789abcdef01234567" length="1" type="application/x-bittorrent"/>
		<pubDate>Thu, 15 Oct 2026 12:00:00 +0800</pubDate>
	</item></channel></rss>`
	result, err := btcrawler.Crawl(context.Background(), loadBundledRule(t, "dmhy"),
		btcrawler.Query{Title: "葬送的芙莉莲", Page: 1, Unfiltered: true},
		btcrawler.StaticFetcher{Response: btcrawler.Response{Body: []byte(response)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Records) != 1 {
		t.Fatalf("unexpected dmhy records: %+v", result.Records)
	}
	if result.Records[0].SizeBytes != nil {
		t.Fatalf("dmhy placeholder length=1 must be dropped, got %d", *result.Records[0].SizeBytes)
	}
	if result.Records[0].Fansub != "喵萌奶茶屋" {
		t.Fatalf("want CJK fansub 喵萌奶茶屋, got %q", result.Records[0].Fansub)
	}
}

func TestCrawlRequestURLRespectsAllowedHosts(t *testing.T) {
	mikan := loadBundledRule(t, "mikan")
	// 允许域名下的番剧页 RSS 可以通过
	var seenURL string
	fetcher := funcFetcher(func(_ context.Context, req btcrawler.Request) (btcrawler.Response, error) {
		seenURL = req.URL
		return btcrawler.Response{URL: req.URL, Body: []byte(`<?xml version="1.0"?><rss version="2.0"><channel></channel></rss>`)}, nil
	})
	if _, err := btcrawler.Crawl(context.Background(), mikan,
		btcrawler.Query{RequestURL: "https://mikanime.tv/RSS/Bangumi?bangumiId=3141", Unfiltered: true}, fetcher); err != nil {
		t.Fatalf("allowed mikanime.tv RequestURL failed: %v", err)
	}
	if seenURL != "https://mikanime.tv/RSS/Bangumi?bangumiId=3141" {
		t.Fatalf("unexpected RequestURL: %s", seenURL)
	}
	if _, err := btcrawler.Crawl(context.Background(), mikan,
		btcrawler.Query{RequestURL: "https://mikanani.me/RSS/Bangumi?bangumiId=3141", Unfiltered: true}, fetcher); err != nil {
		t.Fatalf("allowed mikanani.me RequestURL failed: %v", err)
	}
	if seenURL != "https://mikanani.me/RSS/Bangumi?bangumiId=3141" {
		t.Fatalf("unexpected RequestURL: %s", seenURL)
	}
	// 非 allowed_hosts 必须被拒绝
	if _, err := btcrawler.Crawl(context.Background(), mikan,
		btcrawler.Query{RequestURL: "https://evil.example/RSS/Bangumi?bangumiId=3141", Unfiltered: true}, fetcher); err == nil {
		t.Fatal("RequestURL outside allowed_hosts must fail")
	}
}

type funcFetcher func(context.Context, btcrawler.Request) (btcrawler.Response, error)

func (f funcFetcher) Fetch(ctx context.Context, req btcrawler.Request) (btcrawler.Response, error) {
	return f(ctx, req)
}

func TestMikanRuleKeepsReleasesWithoutSize(t *testing.T) {
	response := `<?xml version="1.0"?><rss version="2.0" xmlns:mikan="https://mikanani.me/0.1/"><channel><item>
		<title>[北宇治字幕组] 葬送的芙莉莲 [38][WebRip][HEVC_AAC][简繁日内封]</title>
		<link>https://mikanani.me/Home/Episode/0123456789abcdef0123456789abcdef01234567</link>
		<enclosure url="https://mikanani.me/Download/20260101/0123456789abcdef0123456789abcdef01234567.torrent"/>
	</item></channel></rss>`
	result, err := btcrawler.Crawl(context.Background(), loadBundledRule(t, "mikan"),
		btcrawler.Query{Title: "葬送的芙莉莲", Page: 1, Unfiltered: true},
		btcrawler.StaticFetcher{Response: btcrawler.Response{Body: []byte(response)}})
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Records) != 1 || result.Records[0].SizeBytes != nil {
		t.Fatalf("mikan release without contentLength was dropped: %+v diagnostics=%+v", result.Records, result.Diagnostics)
	}
}

func TestAniBTRuleExtractsMagnetTorrentURLFansubAndSize(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("..", "..", "fixtures", "responses", "anibt.xml"))
	if err != nil {
		t.Fatalf("read anibt fixture: %v", err)
	}
	res, err := btcrawler.Crawl(context.Background(), loadBundledRule(t, "anibt"),
		btcrawler.Query{Title: "葬送的芙莉莲", Page: 1, Unfiltered: true},
		btcrawler.StaticFetcher{Response: btcrawler.Response{Body: fixture}})
	if err != nil {
		t.Fatalf("crawl anibt fixture: %v", err)
	}
	if len(res.Records) != 1 {
		t.Fatalf("expected 1 anibt record, got %d diagnostics=%+v", len(res.Records), res.Diagnostics)
	}
	rec := res.Records[0]
	if rec.InfoHash != "0123456789abcdef0123456789abcdef01234567" {
		t.Fatalf("unexpected infohash: %q", rec.InfoHash)
	}
	if rec.TorrentURL != "https://anibt.net/api/torrent/rel_example1.torrent" {
		t.Fatalf("unexpected torrent url: %q", rec.TorrentURL)
	}
	if rec.Fansub != "LoliHouse" {
		t.Fatalf("unexpected fansub: %q", rec.Fansub)
	}
	if rec.SizeBytes == nil || *rec.SizeBytes != 409803647 {
		t.Fatalf("unexpected size: %v", rec.SizeBytes)
	}
}
