package hls

import (
	"strings"
	"testing"
)

func hasViolation(vs []Violation, code string) bool {
	for _, v := range vs {
		if v.Code == code {
			return true
		}
	}
	return false
}

func violationSummary(vs []Violation) string {
	parts := make([]string, 0, len(vs))
	for _, v := range vs {
		parts = append(parts, v.Code+": "+v.Message)
	}
	return strings.Join(parts, " | ")
}

func checkViolationCodes(t *testing.T, vs []Violation, want ...string) {
	t.Helper()
	for _, code := range want {
		if !hasViolation(vs, code) {
			t.Errorf("missing violation %q; got: %s", code, violationSummary(vs))
		}
	}
}

func mustParseMasterRaw(t *testing.T, raw string) *Master {
	t.Helper()
	m, err := ParseMaster(raw, "https://example.test/master.m3u8")
	if err != nil {
		t.Fatalf("ParseMaster: %v", err)
	}
	return m
}

func mustParseMediaRaw(t *testing.T, raw string) *MediaPlaylist {
	t.Helper()
	p, err := ParseMedia(raw, "https://example.test/live/index.m3u8?token=abc", nil)
	if err != nil {
		t.Fatalf("ParseMedia: %v", err)
	}
	return p
}

const validMasterPlaylist = `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-START:TIME-OFFSET=-5.5,PRECISE=YES
#EXT-X-DEFINE:NAME="cdn",VALUE="https://cdn.example"
#EXT-X-SESSION-DATA:DATA-ID="com.example.title",VALUE="Demo",LANGUAGE="en"
#EXT-X-SESSION-DATA:DATA-ID="com.example.meta",URI="meta.json",FORMAT=JSON
#EXT-X-SESSION-KEY:METHOD=AES-128,URI="key.bin",IV=0x000102030405060708090A0B0C0D0E0F,KEYFORMAT="identity",KEYFORMATVERSIONS="1"
#EXT-X-CONTENT-STEERING:SERVER-URI="steer.json",PATHWAY-ID="A"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="aud",NAME="English",LANGUAGE="en",DEFAULT=YES,AUTOSELECT=YES,CHANNELS="2",BIT-DEPTH=16,SAMPLE-RATE=48000,URI="{$cdn}/a/en.m3u8",STABLE-RENDITION-ID="aud-en"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="sub",NAME="English",LANGUAGE="en",FORCED=NO,DEFAULT=NO,AUTOSELECT=YES,URI="{$cdn}/s/en.m3u8"
#EXT-X-MEDIA:TYPE=CLOSED-CAPTIONS,GROUP-ID="cc",NAME="English",LANGUAGE="en",INSTREAM-ID="SERVICE1"
#EXT-X-MEDIA:TYPE=VIDEO,GROUP-ID="vid",NAME="Main",URI="{$cdn}/v/multi.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=5000000,AVERAGE-BANDWIDTH=4500000,SCORE=4.5,CODECS="hvc1.1.6.L93.B0,mp4a.40.2",SUPPLEMENTAL-CODECS="lvc1",RESOLUTION=1920x1080,FRAME-RATE=59.94,HDCP-LEVEL=TYPE-0,ALLOWED-CPC="com.example.drm:HDCP-2",VIDEO-RANGE=PQ,REQ-VIDEO-LAYOUT="CH-MONO,PROJ-RECT",AUDIO="aud",VIDEO="vid",SUBTITLES="sub",CLOSED-CAPTIONS="cc",PATHWAY-ID="A",STABLE-VARIANT-ID="v-main"
{$cdn}/v/main.m3u8
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=500000,AVERAGE-BANDWIDTH=400000,SCORE=4.4,CODECS="hvc1.1.6.L93.B0",RESOLUTION=1920x1080,VIDEO="vid",PATHWAY-ID="A",STABLE-VARIANT-ID="iframe-main",URI="{$cdn}/v/iframe.m3u8"
#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=20000,RESOLUTION=320x180,CODECS="jpeg",URI="{$cdn}/img/tiles.m3u8"
`

const validMediaPlaylist = `#EXTM3U
#EXT-X-VERSION:8
#EXT-X-TARGETDURATION:4
#EXT-X-MEDIA-SEQUENCE:10
#EXT-X-DISCONTINUITY-SEQUENCE:2
#EXT-X-DEFINE:NAME="dir",VALUE="v1"
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES,CAN-SKIP-UNTIL=24,HOLD-BACK=12,PART-HOLD-BACK=1.5
#EXT-X-PART-INF:PART-TARGET=0.5
#EXT-X-MAP:URI="{$dir}/init.mp4",BYTERANGE="720@0"
#EXT-X-KEY:METHOD=AES-128,URI="key.bin",IV=0x000102030405060708090A0B0C0D0E0F
#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00.000Z
#EXT-X-DATERANGE:ID="ad1",CLASS="com.example.ad",START-DATE="2026-01-01T00:00:01.000Z",DURATION=10,X-AD="x"
#EXT-X-PART:DURATION=0.5,URI="p0.m4s",BYTERANGE="100@720",INDEPENDENT=YES
#EXT-X-PART:DURATION=0.5,URI="p0.m4s",BYTERANGE="120"
#EXTINF:1.0,
seg10.m4s
#EXT-X-PART:DURATION=0.5,URI="p1.m4s",INDEPENDENT=YES
#EXT-X-PRELOAD-HINT:TYPE=PART,URI="p2.m4s",BYTERANGE-START=0
#EXT-X-RENDITION-REPORT:URI="low.m3u8",LAST-MSN=11,LAST-PART=0
`

func TestValidateMasterAndMediaCompliant(t *testing.T) {
	m := mustParseMasterRaw(t, validMasterPlaylist)
	if vs := ValidateMaster(m); len(vs) != 0 {
		t.Fatalf("valid master violations: %s", violationSummary(vs))
	}
	v := m.Variants[0]
	if v.Score != 4.5 || v.SupplementalCodecs != "lvc1" || v.HDCPLevel != "TYPE-0" ||
		v.ReqVideoLayout != "CH-MONO,PROJ-RECT" || v.AllowedCPC == "" {
		t.Errorf("new EXT-X-STREAM-INF attributes not parsed: %+v", v)
	}
	if len(m.Media) == 0 || m.Media[0].BitDepth != 16 || m.Media[0].SampleRate != 48000 {
		t.Errorf("EXT-X-MEDIA BIT-DEPTH/SAMPLE-RATE not parsed: %+v", m.Media)
	}
	if !strings.Contains(v.URI, "https://cdn.example/v/main.m3u8") {
		t.Errorf("variable substitution {$cdn} in URI failed: %q", v.URI)
	}
	if len(m.IFrameVariants) != 1 || m.IFrameVariants[0].Score != 4.4 {
		t.Errorf("I-frame attributes: %+v", m.IFrameVariants)
	}
	p := mustParseMediaRaw(t, validMediaPlaylist)
	if vs := ValidateMedia(p); len(vs) != 0 {
		t.Fatalf("valid media violations: %s", violationSummary(vs))
	}
}

func TestValidateMasterRules(t *testing.T) {
	// Missing EXTM3U and empty playlist.
	vs := ValidateMaster(mustParseMasterRaw(t, "#EXT-X-STREAM-INF:BANDWIDTH=1000\nv.m3u8\n"))
	checkViolationCodes(t, vs, "extm3u")
	vs = ValidateMaster(mustParseMasterRaw(t, "#EXTM3U\n"))
	checkViolationCodes(t, vs, "master-empty")

	// STREAM-INF attribute and missing URI validation.
	raw := `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-STREAM-INF:RESOLUTION=bad,FRAME-RATE=0,SCORE=-1,STABLE-VARIANT-ID="bad id",HDCP-LEVEL=TYPE-9,REQ-VIDEO-LAYOUT="CH-MONO,"
v.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=1000
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "stream-bandwidth", "stream-resolution", "stream-framerate", "stream-score",
		"stream-stable-id", "stream-hdcp", "req-layout", "stream-uri")

	// I-FRAME-STREAM-INF constraints.
	raw = `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-I-FRAME-STREAM-INF:FRAME-RATE=30,AUDIO="a",URI="iframe.m3u8"
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=1000,RESOLUTION=10x0,URI="iframe2.m3u8"
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "iframe-attr")

	// EXT-X-MEDIA constraints.
	raw = `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-MEDIA:TYPE=BAD,GROUP-ID="g",NAME="n",URI="x.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,NAME="n2"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g2",URI="x.m3u8"
#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID="s"
#EXT-X-MEDIA:TYPE=CLOSED-CAPTIONS,GROUP-ID="cc",NAME="cc",URI="cc.m3u8",INSTREAM-ID="CC9"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g",NAME="forced",FORCED=YES,CHANNELS="0",BIT-DEPTH=-1,SAMPLE-RATE=x,STABLE-RENDITION-ID="bad id",URI="a.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g",NAME="auto",DEFAULT=YES,AUTOSELECT=NO,URI="b.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g",NAME="auto",DEFAULT=YES,URI="c.m3u8"
#EXT-X-MEDIA:TYPE=VIDEO,GROUP-ID="v",NAME="v",CHANNELS="2",URI="v.m3u8"
#EXT-X-STREAM-INF:BANDWIDTH=1000
v.m3u8
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "media-type", "media-group", "media-name", "media-uri", "media-instream",
		"media-forced", "media-channels", "media-audio-attrs", "media-stable-id", "media-default-auto",
		"media-duplicate", "media-default-dup")

	// Group references, CLOSED-CAPTIONS=NONE consistency and group parity.
	raw = `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g1",NAME="English",LANGUAGE="en",URI="a1.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g2",NAME="Spanish",LANGUAGE="es",URI="a2.m3u8"
#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID="g3",NAME="English",LANGUAGE="fr",URI="a3.m3u8"
#EXT-X-MEDIA:TYPE=CLOSED-CAPTIONS,GROUP-ID="cc",NAME="CC",INSTREAM-ID="CC1"
#EXT-X-STREAM-INF:BANDWIDTH=1000,AUDIO="missing",VIDEO="v",SUBTITLES="s",CLOSED-CAPTIONS="NONE",PATHWAY-ID="p1"
v1.m3u8
#EXT-X-STREAM-INF:BANDWIDTH=2000,AUDIO="g1",CLOSED-CAPTIONS="cc"
v2.m3u8
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=100,VIDEO="v",URI="i.m3u8"
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "group-ref", "cc-none-consistency", "media-group-members", "media-group-attrs")

	// SESSION-DATA / SESSION-KEY / Content Steering.
	raw = `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-SESSION-DATA:VALUE="x"
#EXT-X-SESSION-DATA:DATA-ID="d",VALUE="x",URI="u.json",FORMAT=XML,LANGUAGE="en"
#EXT-X-SESSION-DATA:DATA-ID="d",VALUE="x",LANGUAGE="en"
#EXT-X-SESSION-DATA:DATA-ID="d",VALUE="y",LANGUAGE="en"
#EXT-X-SESSION-KEY:METHOD=NONE,URI="k"
#EXT-X-SESSION-KEY:METHOD=AES-128,URI="k"
#EXT-X-SESSION-KEY:METHOD=AES-128,URI="k"
#EXT-X-CONTENT-STEERING:SERVER-URI="s.json",PATHWAY-ID="missing"
#EXT-X-CONTENT-STEERING:SERVER-URI=""
#EXT-X-STREAM-INF:BANDWIDTH=1000
v.m3u8
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "session-data", "session-key-method", "session-key-duplicate",
		"steering", "steering-pathway")

	// DEFINE validation.
	raw = `#EXTM3U
#EXT-X-VERSION:12
#EXT-X-DEFINE:IMPORT="x"
#EXT-X-DEFINE:NAME="novalue",VALUE="v"
#EXT-X-DEFINE:NAME="bad name",VALUE="v"
#EXT-X-DEFINE:NAME="dup",VALUE="a"
#EXT-X-DEFINE:NAME="dup",VALUE="b"
#EXT-X-DEFINE:NAME="a",IMPORT="b"
#EXT-X-STREAM-INF:BANDWIDTH=1000
v.m3u8
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "define", "define-import")

	// Duplicate attributes / tags.
	raw = `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-VERSION:9
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-STREAM-INF:BANDWIDTH=1000,BANDWIDTH=2000
v.m3u8
`
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "version-tag", "duplicate-tag", "attr-duplicate")

	// Mixed media-playlist tags in a multivariant playlist.
	raw = "#EXTM3U\n#EXT-X-VERSION:12\n#EXT-X-TARGETDURATION:4\n#EXT-X-STREAM-INF:BANDWIDTH=1000\nv.m3u8\n"
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "mixed-tags")
}

func TestValidateMasterVersionRequirements(t *testing.T) {
	// SERVICE requires v7.
	raw := "#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-MEDIA:TYPE=CLOSED-CAPTIONS,GROUP-ID=\"cc\",NAME=\"cc\",INSTREAM-ID=\"SERVICE1\"\n#EXT-X-STREAM-INF:BANDWIDTH=1000,CLOSED-CAPTIONS=\"cc\"\nv.m3u8\n"
	vs := ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "version")
	if !strings.Contains(violationSummary(vs), "version 7") {
		t.Errorf("expected version 7 requirement: %s", violationSummary(vs))
	}
	// Variable substitution requires v8.
	raw = "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-DEFINE:NAME=\"x\",VALUE=\"v\"\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n{$x}.m3u8\n"
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "version")
	if !strings.Contains(violationSummary(vs), "version 8") {
		t.Errorf("expected version 8 requirement: %s", violationSummary(vs))
	}
	// REQ-* requires v12.
	raw = "#EXTM3U\n#EXT-X-VERSION:11\n#EXT-X-STREAM-INF:BANDWIDTH=1000,REQ-VIDEO-LAYOUT=\"CH-MONO\"\nv.m3u8\n"
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	if !strings.Contains(violationSummary(vs), "version 12") {
		t.Errorf("expected version 12 requirement: %s", violationSummary(vs))
	}
	// INSTREAM-ID for non-CLOSED-CAPTIONS requires v13.
	raw = "#EXTM3U\n#EXT-X-VERSION:12\n#EXT-X-MEDIA:TYPE=AUDIO,GROUP-ID=\"a\",NAME=\"a\",URI=\"a.m3u8\",INSTREAM-ID=\"EXT1\"\n#EXT-X-STREAM-INF:BANDWIDTH=1000,AUDIO=\"a\"\nv.m3u8\n"
	vs = ValidateMaster(mustParseMasterRaw(t, raw))
	if !strings.Contains(violationSummary(vs), "version 13") {
		t.Errorf("expected version 13 requirement: %s", violationSummary(vs))
	}
}

func TestValidateMediaStructure(t *testing.T) {
	// Missing EXTM3U, target duration and EXTINF.
	vs := ValidateMedia(mustParseMediaRaw(t, "#EXT-X-TARGETDURATION:4\n"))
	checkViolationCodes(t, vs, "extm3u")

	raw := "#EXTM3U\n#EXT-X-VERSION:6\nseg.ts\n#EXT-X-ENDLIST\n"
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "targetdur", "extinf-missing")

	// EXTINF issues and target duration exceeded.
	raw = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:4
#EXT-X-MEDIA-SEQUENCE:1
#EXTINF:4.6,
a.ts
#EXTINF:0,
b.ts
#EXTINF:abc,
c.ts
#EXT-X-ENDLIST
`
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "targetdur-exceeded", "extinf")

	// EXTINF without URI.
	raw = "#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-TARGETDURATION:4\n#EXTINF:2.0,\n"
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "extinf")

	// Media/discontinuity sequence ordering, invalid playlist type, bitrate, PDT.
	raw = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:4
#EXT-X-PLAYLIST-TYPE:LIVE
#EXT-X-BITRATE:0
#EXT-X-PROGRAM-DATE-TIME:not-a-date
#EXTINF:2.0,
a.ts
#EXT-X-DISCONTINUITY-SEQUENCE:1
#EXT-X-MEDIA-SEQUENCE:5
#EXT-X-DISCONTINUITY
#EXTINF:2.0,
b.ts
#EXT-X-ENDLIST
`
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "playlist-type", "bitrate", "pdt", "media-seq-order", "disc-seq-order")

	// Duplicate media playlist tags and attributes.
	raw = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:4
#EXT-X-TARGETDURATION:4
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-INDEPENDENT-SEGMENTS
#EXT-X-START:TIME-OFFSET=1
#EXT-X-START:TIME-OFFSET=1
#EXTINF:2.0,
a.ts
#EXT-X-ENDLIST
#EXT-X-ENDLIST
`
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "version-tag", "duplicate-tag")

	// Mixed multivariant tags in a media playlist.
	raw = "#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-TARGETDURATION:4\n#EXT-X-STREAM-INF:BANDWIDTH=1000\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n"
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "mixed-tags")

	// START validation.
	raw = "#EXTM3U\n#EXT-X-VERSION:6\n#EXT-X-TARGETDURATION:4\n#EXT-X-START:PRECISE=MAYBE\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n"
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "start")
}

func TestValidateMediaVersionRequirements(t *testing.T) {
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"iv-v2", "#EXTM3U\n#EXT-X-VERSION:1\n#EXT-X-TARGETDURATION:4\n#EXT-X-KEY:METHOD=AES-128,URI=\"k\",IV=0x000102030405060708090A0B0C0D0E0F\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n", "version 2"},
		{"float-extinf-v3", "#EXTM3U\n#EXT-X-VERSION:2\n#EXT-X-TARGETDURATION:4\n#EXTINF:2.5,\na.ts\n#EXT-X-ENDLIST\n", "version 3"},
		{"byterange-v4", "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXTINF:2.0,\n#EXT-X-BYTERANGE:100@0\na.ts\n#EXT-X-ENDLIST\n", "version 4"},
		{"iframes-only-v4", "#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:4\n#EXT-X-I-FRAMES-ONLY\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n", "version 4"},
		{"map-iframe-v5", "#EXTM3U\n#EXT-X-VERSION:4\n#EXT-X-TARGETDURATION:4\n#EXT-X-I-FRAMES-ONLY\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:2.0,\na.m4s\n#EXT-X-ENDLIST\n", "version 5"},
		{"map-v6", "#EXTM3U\n#EXT-X-VERSION:5\n#EXT-X-TARGETDURATION:4\n#EXT-X-MAP:URI=\"init.mp4\"\n#EXTINF:2.0,\na.m4s\n#EXT-X-ENDLIST\n", "version 6"},
		{"v7-var-substitution", "#EXTM3U\n#EXT-X-VERSION:7\n#EXT-X-TARGETDURATION:4\n#EXT-X-DEFINE:NAME=\"x\",VALUE=\"a\"\n#EXTINF:2.0,\n{$x}.ts\n#EXT-X-ENDLIST\n", "version 8"},
		{"v8-skip", "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-TARGETDURATION:4\n#EXT-X-SKIP:SKIPPED-SEGMENTS=2\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n", "version 9"},
		{"v9-skip-dateranges", "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-TARGETDURATION:4\n#EXT-X-SKIP:SKIPPED-SEGMENTS=2,RECENTLY-REMOVED-DATERANGES=\"a\"\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n", "version 10"},
		{"v10-queryparam", "#EXTM3U\n#EXT-X-VERSION:10\n#EXT-X-TARGETDURATION:4\n#EXT-X-DEFINE:QUERYPARAM=\"token\"\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n", "version 11"},
		{"v11-req-attr", "#EXTM3U\n#EXT-X-VERSION:11\n#EXT-X-TARGETDURATION:4\n#EXT-X-PART-INF:PART-TARGET=0.5\n#EXT-X-SERVER-CONTROL:PART-HOLD-BACK=1.5\n#EXT-X-PART:DURATION=0.5,URI=\"p.m4s\",REQ-FOO=\"bar\"\n#EXT-X-ENDLIST\n", "version 12"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			vs := ValidateMedia(mustParseMediaRaw(t, tc.raw))
			checkViolationCodes(t, vs, "version")
			if !strings.Contains(violationSummary(vs), tc.want) {
				t.Errorf("want %q in violations: %s", tc.want, violationSummary(vs))
			}
		})
	}
}

func TestValidateMediaKeysMapsByteRanges(t *testing.T) {
	raw := `#EXTM3U
#EXT-X-VERSION:8
#EXT-X-TARGETDURATION:4
#EXT-X-KEY:METHOD=NONE,URI="key.bin"
#EXT-X-KEY:METHOD=AES-128,URI=""
#EXT-X-KEY:METHOD=AES-128,URI="k.bin",IV=0x1234,KEYFORMATVERSIONS="1/0"
#EXT-X-KEY:METHOD=SAMPLE-AES-CTR,URI="k2.bin",IV=0x000102030405060708090A0B0C0D0E0F
#EXT-X-KEY:METHOD=ROT13,URI="k3.bin"
#EXT-X-MAP:BYTERANGE="100"
#EXT-X-MAP:URI="init.mp4",BYTERANGE="100"
#EXT-X-BYTERANGE:bad
#EXT-X-BYTERANGE:100
#EXTINF:2.0,
a.m4s
#EXT-X-ENDLIST
`
	vs := ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "key-none-attrs", "key-uri", "key-iv", "key-keyformatversions",
		"key-ctr-iv", "key-method", "map-attr", "byterange")

	// AES-128 encrypted MAP without IV.
	raw = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:4
#EXT-X-KEY:METHOD=AES-128,URI="k.bin"
#EXT-X-MAP:URI="init.mp4"
#EXTINF:2.0,
a.m4s
#EXT-X-ENDLIST
`
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "map-iv")

	// Omitted BYTERANGE offset is valid only after a previous sub-range.
	raw = `#EXTM3U
#EXT-X-VERSION:6
#EXT-X-TARGETDURATION:4
#EXT-X-MAP:URI="init.mp4",BYTERANGE="720@0"
#EXTINF:2.0,
#EXT-X-BYTERANGE:100@720
a.m4s
#EXTINF:2.0,
#EXT-X-BYTERANGE:120
a.m4s
#EXT-X-ENDLIST
`
	if vs := ValidateMedia(mustParseMediaRaw(t, raw)); len(vs) != 0 {
		t.Errorf("valid chained BYTERANGE violations: %s", violationSummary(vs))
	}
}

func TestValidateMediaLLHLS(t *testing.T) {
	// Parts without PART-INF, bad part attrs and durations.
	raw := `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-TARGETDURATION:4
#EXT-X-PART-INF:PART-TARGET=1.0
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES,HOLD-BACK=8,CAN-SKIP-UNTIL=20,PART-HOLD-BACK=1.0
#EXT-X-PART:DURATION=0.5,URI="p0.m4s"
#EXT-X-PART:DURATION=1.5,URI="p1.m4s"
#EXT-X-PART:URI="p2.m4s"
#EXT-X-PART:DURATION=0.5,URI="p3.m4s",BYTERANGE="100"
#EXT-X-PRELOAD-HINT:TYPE=MEDIA,BYTERANGE-START=-1
#EXT-X-RENDITION-REPORT:LAST-MSN=-1
#EXT-X-ENDLIST
`
	vs := ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "hls-holdback", "llhls-holdback", "skipuntil",
		"part-duration", "part-attr", "hint-attr", "report-attr", "hint-endlist")

	// Parts without PART-INF and PART-INF without SERVER-CONTROL/PART-HOLD-BACK.
	vs = ValidateMedia(mustParseMediaRaw(t, "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-TARGETDURATION:4\n#EXT-X-PART:DURATION=0.5,URI=\"p.m4s\"\n"))
	checkViolationCodes(t, vs, "llhls-partinf")
	vs = ValidateMedia(mustParseMediaRaw(t, "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-TARGETDURATION:4\n#EXT-X-PART-INF:PART-TARGET=0.5\n"))
	checkViolationCodes(t, vs, "llhls-holdback")
	vs = ValidateMedia(mustParseMediaRaw(t, "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-TARGETDURATION:4\n#EXT-X-PART-INF:PART-TARGET=0.5\n#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=YES\n"))
	checkViolationCodes(t, vs, "llhls-holdback")
	vs = ValidateMedia(mustParseMediaRaw(t, "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-TARGETDURATION:4\n#EXT-X-SERVER-CONTROL:CAN-SKIP-DATERANGES=YES,HOLD-BACK=12\n"))
	checkViolationCodes(t, vs, "skipdateranges")

	// SKIP rules.
	raw = "#EXTM3U\n#EXT-X-VERSION:10\n#EXT-X-TARGETDURATION:4\n#EXT-X-SKIP:SKIPPED-SEGMENTS=0\n#EXT-X-SKIP:SKIPPED-SEGMENTS=2\n#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n"
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "skip")
}

func TestValidateMediaDateRanges(t *testing.T) {
	base := "#EXTM3U\n#EXT-X-VERSION:9\n#EXT-X-TARGETDURATION:4\n"
	// Missing PDT, missing ID, first tag missing START-DATE, bad dates/durations.
	raw := base + `#EXT-X-DATERANGE:CLASS="c",START-DATE="bad",END-DATE="2026-01-01T00:00:00Z",DURATION=-1,PLANNED-DURATION=x,END-ON-NEXT=NO,CUE="PRE,POST"
#EXT-X-DATERANGE:ID="a",START-DATE="2026-01-01T00:00:00Z",END-DATE="2025-12-31T23:59:59Z"
#EXT-X-DATERANGE:ID="b",START-DATE="2026-01-01T00:00:00Z",END-DATE="2026-01-01T00:00:10Z",DURATION=5
#EXT-X-DATERANGE:ID="c",START-DATE="2026-01-01T00:00:00Z",END-ON-NEXT=YES
#EXT-X-DATERANGE:ID="d",START-DATE="2026-01-01T00:00:00Z",CLASS="c",END-ON-NEXT=YES,END-DATE="2026-01-01T00:00:01Z",DURATION=1
#EXT-X-DATERANGE:ID="e",START-DATE="2026-01-01T00:00:00Z",DURATION=5
#EXT-X-DATERANGE:ID="e",DURATION=6
#EXT-X-DATERANGE:ID="nostart",DURATION=1
#EXTINF:2.0,
a.ts
#EXT-X-ENDLIST
`
	vs := ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "daterange-pdt", "daterange-id", "daterange-start", "daterange-date",
		"daterange-duration", "daterange-endonnext", "daterange-cue", "daterange-order",
		"daterange-duration-end", "daterange-conflict")

	// Overlapping ranges in the same CLASS.
	raw = base + `#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00Z
#EXT-X-DATERANGE:ID="r1",CLASS="ad",START-DATE="2026-01-01T00:00:00Z",DURATION=10
#EXT-X-DATERANGE:ID="r2",CLASS="ad",START-DATE="2026-01-01T00:00:05Z",DURATION=10
#EXTINF:2.0,
a.ts
#EXT-X-ENDLIST
`
	vs = ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "daterange-overlap")

	// Valid augmentation and END-ON-NEXT chain.
	raw = base + `#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00Z
#EXT-X-DATERANGE:ID="r1",CLASS="ad",START-DATE="2026-01-01T00:00:00Z",END-ON-NEXT=YES
#EXT-X-DATERANGE:ID="r2",CLASS="ad",START-DATE="2026-01-01T00:00:05Z",DURATION=5
#EXT-X-DATERANGE:ID="r2",X-EXTRA="yes"
#EXTINF:2.0,
a.ts
#EXT-X-ENDLIST
`
	if vs := ValidateMedia(mustParseMediaRaw(t, raw)); len(vs) != 0 {
		t.Errorf("valid daterange playlist violations: %s", violationSummary(vs))
	}
}

func TestValidateMediaDefine(t *testing.T) {
	raw := `#EXTM3U
#EXT-X-VERSION:11
#EXT-X-TARGETDURATION:4
#EXT-X-DEFINE:IMPORT="mastervar"
#EXT-X-DEFINE:NAME="local",VALUE="v"
#EXT-X-DEFINE:NAME="local",VALUE="v2"
#EXT-X-DEFINE:NAME="both",IMPORT="x"
#EXT-X-DEFINE:QUERYPARAM="token"
#EXTINF:2.0,
{$local}.ts
#EXT-X-ENDLIST
`
	p, err := ParseMedia(raw, "https://example.test/live/index.m3u8?token=abc", map[string]string{"mastervar": "m"})
	if err != nil {
		t.Fatal(err)
	}
	vs := ValidateMedia(p)
	// Resolved IMPORT/QUERYPARAM are allowed; duplicates/bad attr combinations are not.
	for _, code := range []string{"define-import", "define-queryparam"} {
		if hasViolation(vs, code) {
			t.Errorf("resolved %s must be allowed in media playlists: %s", code, violationSummary(vs))
		}
	}
	checkViolationCodes(t, vs, "define")

	// Unresolved IMPORT and QUERYPARAM are reported (RFC 8216bis requires the parser to fail).
	raw2 := "#EXTM3U\n#EXT-X-VERSION:11\n#EXT-X-TARGETDURATION:4\n" +
		"#EXT-X-DEFINE:IMPORT=\"missing\"\n#EXT-X-DEFINE:QUERYPARAM=\"absent\"\n" +
		"#EXTINF:2.0,\na.ts\n#EXT-X-ENDLIST\n"
	p2, err := ParseMedia(raw2, "https://example.test/live/index.m3u8?token=abc", nil)
	if err != nil {
		t.Fatal(err)
	}
	checkViolationCodes(t, ValidateMedia(p2), "define-import", "define-queryparam")

	// Master playlist unresolved QUERYPARAM is reported too.
	mraw := "#EXTM3U\n#EXT-X-VERSION:11\n#EXT-X-DEFINE:QUERYPARAM=\"absent\"\n" +
		"#EXT-X-STREAM-INF:BANDWIDTH=1000\nv.m3u8\n"
	m2, err := ParseMaster(mraw, "https://example.test/master.m3u8")
	if err != nil {
		t.Fatal(err)
	}
	checkViolationCodes(t, ValidateMaster(m2), "define-queryparam")
}

func TestValidateInterstitialAndPreloadRules(t *testing.T) {
	base := "#EXTM3U\n#EXT-X-VERSION:8\n#EXT-X-TARGETDURATION:4\n#EXT-X-MEDIA-SEQUENCE:1\n" +
		"#EXT-X-PROGRAM-DATE-TIME:2026-01-01T00:00:00Z\n"
	raw := base +
		"#EXT-X-DATERANGE:ID=\"bad-none\",CLASS=\"com.apple.hls.interstitial\",START-DATE=\"2026-01-01T00:00:01Z\",DURATION=5\n" +
		"#EXT-X-DATERANGE:ID=\"bad-both\",CLASS=\"com.apple.hls.interstitial\",START-DATE=\"2026-01-01T00:00:01Z\",DURATION=5,X-ASSET-URI=\"rel/ad.m3u8\",X-ASSET-LIST=\"list.json\"\n" +
		"#EXT-X-DATERANGE:ID=\"bad-values\",CLASS=\"com.apple.hls.interstitial\",START-DATE=\"2026-01-01T00:00:01Z\",DURATION=5,X-ASSET-URI=\"https://ads.example/a.m3u8\",X-RESUME-OFFSET=abc,X-PLAYOUT-LIMIT=-1,X-SNAP=\"\",X-RESTRICT=\"\",X-CONTENT-MAY-VARY=MAYBE,X-TIMELINE-OCCUPIES=POINTLESS,X-TIMELINE-STYLE=FLASH,X-SKIP-CONTROL-OFFSET=abc,X-SKIP-CONTROL-DURATION=-2,X-SKIP-CONTROL-LABEL-ID=\"bad id!\"\n" +
		"#EXT-X-DATERANGE:ID=\"bad-class\",START-DATE=\"2026-01-01T00:00:01Z\",DURATION=5,X-ASSET-URI=\"https://ads.example/a.m3u8\"\n" +
		"#EXT-X-DATERANGE:ID=\"bad-preload\",CLASS=\"com.apple.hls.preload\",START-DATE=\"2026-01-01T00:00:01Z\",DURATION=5,X-URI=\"\",CUE=\"PRE\",END-ON-NEXT=NO\n" +
		"#EXTINF:4.0,\nseg.ts\n#EXT-X-ENDLIST\n"
	vs := ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "interstitial", "preload")
	// Verify each rule family produced at least one interstitial/preload finding.
	var intMsg, preMsg string
	for _, v := range vs {
		if v.Code == "interstitial" {
			intMsg = v.Message
		}
		if v.Code == "preload" {
			preMsg = v.Message
		}
	}
	if intMsg == "" || preMsg == "" {
		t.Errorf("missing messages: interstitial=%q preload=%q vs=%s", intMsg, preMsg, violationSummary(vs))
	}

	// Preload missing X-TARGET-ID / X-TARGET-CLASS and DURATION/END-DATE.
	raw2 := base + "#EXT-X-DATERANGE:ID=\"pl\",CLASS=\"com.apple.hls.preload\",START-DATE=\"2026-01-01T00:00:01Z\",X-URI=\"u.json\"\n" +
		"#EXTINF:4.0,\nseg.ts\n#EXT-X-ENDLIST\n"
	checkViolationCodes(t, ValidateMedia(mustParseMediaRaw(t, raw2)), "preload")
}

func TestValidateMediaPreloadHintDuplicates(t *testing.T) {
	raw := `#EXTM3U
#EXT-X-VERSION:9
#EXT-X-TARGETDURATION:4
#EXT-X-PART-INF:PART-TARGET=0.5
#EXT-X-SERVER-CONTROL:CAN-BLOCK-RELOAD=NO,HOLD-BACK=12,PART-HOLD-BACK=1.0
#EXT-X-PRELOAD-HINT:TYPE=PART,URI="a.m4s"
#EXT-X-PRELOAD-HINT:TYPE=PART,URI="b.m4s"
#EXT-X-PRELOAD-HINT:TYPE=MAP,URI="i1.mp4"
#EXT-X-PRELOAD-HINT:TYPE=MAP,URI="i2.mp4"
`
	vs := ValidateMedia(mustParseMediaRaw(t, raw))
	checkViolationCodes(t, vs, "hint-attr")
}

func TestValidateMasterAverageBandwidth(t *testing.T) {
	raw := `#EXTM3U
#EXT-X-STREAM-INF:BANDWIDTH=1000,AVERAGE-BANDWIDTH=2000
v.m3u8
#EXT-X-I-FRAME-STREAM-INF:BANDWIDTH=500,AVERAGE-BANDWIDTH=600,URI="i.m3u8"
#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=100,AVERAGE-BANDWIDTH=abc,RESOLUTION=64x36,URI="img.m3u8"
#EXT-X-IMAGE-STREAM-INF:BANDWIDTH=100,AVERAGE-BANDWIDTH=120,RESOLUTION=64x36,URI="img2.m3u8"
`
	vs := ValidateMaster(mustParseMasterRaw(t, raw))
	checkViolationCodes(t, vs, "stream-bandwidth", "iframe-attr", "image-stream")
}
