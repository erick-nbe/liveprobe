package ui

import (
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/charmbracelet/x/ansi"
)

type glossaryEntry struct {
	Term string
	Def  string
}

var glossaryEntries = []glossaryEntry{
	{"Variant", "One rendition/representation discovered in the manifest (video, audio, subtitle, iframe, image) probed separately."},
	// Protocols and manifests
	{"HLS", "HTTP Live Streaming (RFC 8216/8216bis): Apple's segmented streaming protocol based on M3U8 playlists."},
	{"HLS validation", "Structural RFC 8216bis checks applied to every multivariant and media playlist; findings surface as hls-spec-* issues and the hls.playlist-structure conformance check."},
	{"MPD validation", "Structural ISO 23009-1 / DASH-IF checks plus XSD-derived validation applied to every parsed MPD; findings surface as dash-spec-* issues and the dash.mpd-structure conformance check."},
	{"MPD XSD", "MPEG-DASH MPD XML Schema validation (ISO/IEC 23009-1 6th edition): element order/cardinality, unknown/missing/prohibited attributes, simple-type enums/patterns/lists/bounds and text content; issues surface as dash-spec-mpd-xsd-*."},
	{"ISO DASH profiles", "ISO/IEC 23009-1 profile rules for Live, On-Demand and extended profiles: required SegmentTemplate/SegmentBase addressing, static MPD for on-demand, Period addressing restrictions and multi-video main role."},
	{"CMAF profile", "DASH CMAF core profile (urn:mpeg:dash:profile:cmaf:2019): MPD rules (contentType/mimeType, alignment, startWithSAP 1/2, containerProfiles brand, self-initializing subsegmentStartsWithSAP) plus engine media checks for init ftyp brands cmfc/cmf2, segment styp brands msdh/msix and sidx reference_type/SAP/timescale/reference_ID (cmaf-brand/cmaf-sidx issues)."},
	{"DASH descriptors", "DASH annotations parsed into the MPD model and validated: ProgramInformation, Accessibility, Viewpoint, Rating, Label/GroupLabel, ContentComponent, SubRepresentation, Subset and FramePacking."},
	{"ProgramInformation", "DASH MPD metadata (lang, moreInformationURL, Title, Source, Copyright); multiple entries require @lang."},
	{"ContentComponent", "DASH AdaptationSet child describing one media content component (id/lang/contentType/par/tag + accessibility/role/rating/viewpoint); id unique and must not repeat AdaptationSet @lang/@contentType/@par."},
	{"SubRepresentation", "DASH element describing a lower-quality sub-representation inside a Representation (level, bandwidth, dependencyLevel, contentComponent, profiles and frame-packing descriptors)."},
	{"Subset", "DASH Period element restricting active AdaptationSet combinations; @contains lists AdaptationSet ids and must be non-empty."},
	{"Label", "DASH Label/GroupLabel element (id, lang, text) annotating AdaptationSets/Representations for selection UIs; same Label id stays on the same MPD level and GroupLabel ids are unique."},
	{"FramePacking", "DASH descriptor signalling frame-packing/stereo arrangement (14496 23001-8 or 13818 URN with value 0-6 and matching codecs/mimeType)."},
	{"Interstitials", "HLS EXT-X-DATERANGE class com.apple.hls.interstitial (RFC 8216bis Appendix D) scheduling alternate/ad content with X-ASSET-URI or X-ASSET-LIST, resume offset, snap/restrict, timeline hints and skip-control attributes; the X-ASSET-LIST JSON is fetched and validated by the engine."},
	{"X-ASSET-LIST", "HLS interstitial asset-list URL pointing to JSON with case-sensitive ASSETS[{URI,DURATION}] (absolute URI, decimal duration) and optional SKIP-CONTROL {OFFSET,DURATION,LABEL-ID}; fetched with cache and reported as interstitial-asset-list issues on failure."},
	{"Preload Date Range", "HLS EXT-X-DATERANGE class com.apple.hls.preload (Appendix F) with X-URI, X-TARGET-ID, X-TARGET-CLASS and DURATION/END-DATE (no CUE/END-ON-NEXT); the engine fetches X-URI and validates it as an HLS playlist or asset-list JSON."},
	{"EXT-X-TARGETDURATION", "HLS media playlist upper bound: every EXTINF rounded to the nearest integer must be <= it; required tag."},
	{"EXT-X-SERVER-CONTROL", "HLS LL-HLS server capabilities: CAN-BLOCK-RELOAD, CAN-SKIP-UNTIL (>=6x target duration), CAN-SKIP-DATERANGES, HOLD-BACK (>=3x target duration) and PART-HOLD-BACK (>=2x part target)."},
	{"EXT-X-START", "HLS tag with preferred playback start offset (TIME-OFFSET required, PRECISE=YES/NO); at most one per playlist."},
	{"RFC 8216bis", "HTTP Live Streaming 2nd Edition (draft-pantos-hls-rfc8216bis): playlist tags, LL-HLS, Content Steering and validation requirements."},
	{"DASH-IF IOP", "DASH Industry Forum Interoperability Points: profiles and guidelines built on ISO/IEC 23009-1, validated by the conformance checklist."},
	{"HbbTV", "HbbTV 1.5 DASH profile (urn:hbbtv:dash:profile:isoff-live:2012): DASH-IF schematron rules forbid subsegmentAlignment=true and subsegmentStartsWithSAP 1/2, constrain SAP=3 targets, Representation BaseURL and SegmentTemplate presence, and require segmentAlignment with DASH-IF guideline."},
	{"DVB-DASH", "ETSI TS 103 285 DVB profile: live vs on-demand profiles, SegmentTemplate/alignment/SAP/maxSegmentDuration, xxx/mp4 mimeType, audio/video constraints, ContentProtection, stpp subtitles, TV-Anytime/SCTE-35 events (including splice_info_section CRC_32, command and descriptor structure validation), reporting, period continuity, limits, UTC timing, HTTPS TLS bitrate advisory, audio bandwidth share, codec profile/level tables (H.264/HEVC/AV1/AC-4/MPEG-H), resolution tables and availabilityTimeOffset <= duration/timescale."},
	{"CTA WAVE", "CTA WAVE test-content media profile (urn:cta:wave:test-content-media-profile:2022) validated for cmaf:2019, static single-Period/single-AdaptationSet structure, ProgramInformation Source/Copyright, SegmentTemplate+SegmentTimeline without startNumber, codecs and mimeType."},
	{"Conformance", "Structured Apple HLS / DASH-IF compliance checklist derived from the live snapshot: pass, warn, fail, info, n/a or pending with evidence."},
	{"LL-HLS", "Low-Latency HLS: HLS extension using partial segments (EXT-X-PART), preload hints and blocking playlist reload to reduce latency."},
	{"LHLS", "Low-latency HLS legacy approach using chunked transfer and EXT-X-PREFETCH / X-Prefetch (Twitch/IVS, Kick)."},
	{"DASH", "Dynamic Adaptive Streaming over HTTP (ISO/IEC 23009-1): XML MPD manifest plus segmented media."},
	{"LL-DASH", "Low-Latency DASH: CMAF chunks delivered progressively with availabilityTimeOffset and availabilityTimeComplete=false."},
	{"MPD", "Media Presentation Description: DASH XML manifest describing periods, adaptation sets, representations and segment addressing."},
	{"MPD Patch", "DASH MPD Patch: incremental manifest update applying add/replace/remove XPath operations to an existing MPD."},
	{"xlink", "XML linking in DASH (xlink:href): pulls Period/AdaptationSet/Representation/EventStream XML from another document (onLoad or lazy onRequest)."},
	{"ContentSteering", "Content Steering (HLS/DASH-IF): JSON endpoint steering clients between equivalent CDN pathways using PATHWAY-PRIORITY, TTL, RELOAD-URI and PATHWAY-CLONES."},
	{"EXT-X-CONTENT-STEERING", "HLS master tag carrying SERVER-URI (steering manifest URL, HTTP or data:) and optional initial PATHWAY-ID."},
	{"PATHWAY-ID", "Identifier of a delivery path (CDN) on EXT-X-CONTENT-STEERING and EXT-X-STREAM-INF/EXT-X-I-FRAME-STREAM-INF; absent variants belong to pathway '.'."},
	{"PATHWAY-PRIORITY", "Ordered list of pathway IDs in a steering manifest; the first recognized non-penalized pathway is applied."},
	{"PATHWAY-CLONES", "Steering manifest entries that create cloned pathways from a BASE-ID applying HOST, PARAMS and HLS PER-VARIANT-URIS/PER-RENDITION-URIS replacements."},
	{"PER-VARIANT-URIS", "HLS Content Steering URI-REPLACEMENT map keyed by STABLE-VARIANT-ID that overrides the playlist URI in a cloned pathway."},
	{"PER-RENDITION-URIS", "HLS Content Steering URI-REPLACEMENT map keyed by STABLE-RENDITION-ID that overrides a rendition (EXT-X-MEDIA) URI in a cloned pathway."},
	{"STABLE-VARIANT-ID", "Stable identifier carried by EXT-X-STREAM-INF/EXT-X-I-FRAME-STREAM-INF used as the key for PER-VARIANT-URIS overrides."},
	{"STABLE-RENDITION-ID", "Stable identifier carried by EXT-X-MEDIA used as the key for PER-RENDITION-URIS overrides."},
	{"_HLS_pathway", "Query parameter optionally sent with steering manifest requests indicating the currently applied pathway ID."},
	{"_HLS_throughput", "Query parameter optionally sent with steering manifest requests carrying the client's current throughput estimate in bits/s."},
	{"serviceLocation", "BaseURL@serviceLocation: selects one of several base URL alternatives, typically according to Content Steering or a pathway priority."},
	{"SegmentTemplate", "DASH segment addressing via URL template ($Number$, $Time$, $Bandwidth$, $RepresentationID$), with duration or SegmentTimeline."},
	{"SegmentTimeline", "DASH S@t/S@d/S@r timeline describing variable segment durations and repeat counts."},
	{"SegmentList", "DASH explicit list of SegmentURL entries (with optional byte ranges)."},
	{"SegmentBase", "DASH single-resource addressing using indexRange / RepresentationIndex (sidx or WebM Cues) to locate subsegments."},
	{"sidx", "Segment Index box in ISO BMFF fMP4: maps presentation time ranges to media byte ranges (supports hierarchical references)."},
	{"BaseURL", "DASH element that resolves relative URLs and can hold byte ranges, serviceLocation alternatives or single-segment resources."},
	{"EventStream", "DASH element carrying timed metadata events (scheme/value, Event@presentationTime), optionally side-loaded via xlink."},
	{"emsg", "ISO BMFF event message box carrying in-band event scheme/value/time/ID inside media segments."},
	{"InbandEventStream", "DASH declaration that timed metadata events are carried in-band (e.g. emsg) for a scheme."},
	{"availabilityTimeOffset", "DASH ATO: shifts segment availability earlier/later than its nominal time; crucial for low-latency delivery."},
	{"availabilityTimeComplete", "DASH ATC=false announces that a segment may still be incomplete when available (streamed chunks)."},
	{"UTCTiming", "DASH clock synchronization element (direct, HTTP ISO/Date/head) used to align client time with the server."},
	{"multi-period", "DASH MPD with multiple Periods; each period can switch variants at its start using Period@start/duration."},
	{"ServiceDescription", "DASH-IF element advertising latency targets/playback rate for low-latency and live streams."},
	{"Resync", "DASH Resync element providing a type and location (dvb:resync) for periodic stream resynchronization."},
	{"Role", "DASH Role scheme identifying rendition purpose (main, alternate, caption, subtitle, dub, commentary...)."},
	{"MPD Refresh", "Policy for reloading a dynamic MPD: periodic refresh with ETag/If-Modified-Since and MPD@minimumUpdatePeriod."},
	// HLS tags and features
	{"EXT-X-KEY", "HLS tag declaring segment encryption method (AES-128, SAMPLE-AES, ...), key URI, IV and KEYFORMAT."},
	{"EXT-X-MAP", "HLS tag pointing to an initialization section (fMP4 moov / EXT-X-MAP) required before media segments."},
	{"EXT-X-PART", "LL-HLS partial segment (sub-segment) with duration, URI and optional INDEPENDENT=YES; enables low-latency playback."},
	{"EXT-X-PRELOAD-HINT", "LL-HLS hint that a next part or segment will become available at a URI, allowing early HTTP requests."},
	{"EXT-X-PREFETCH", "Legacy LHLS tag listing upcoming segment URLs to prefetch over chunked transfer before they enter the playlist."},
	{"EXT-X-TWITCH-PREFETCH", "Twitch/IVS flavour of LHLS prefetch tag, paired with chunked segment responses and Twitch metadata tags."},
	{"PART-HOLD-BACK", "LL-HLS server-control value: recommended client buffer of parts (>= 2-3x PART-TARGET) to absorb network jitter."},
	{"HOLD-BACK", "HLS server-control value: recommended full-segment hold-back; RFC 8216bis requires >=3x target duration (PART-HOLD-BACK >=2x part target)."},
	{"PART-TARGET", "LL-HLS EXT-X-PART-INF PART-TARGET: maximum partial segment duration used for hold-back and blocking reload."},
	{"Blocking Playlist Reload", "LL-HLS feature (CAN-BLOCK-RELOAD=YES): playlist request blocks until a requested media sequence/part exists."},
	{"Preload Hints", "LL-HLS feature announcing the next part/segment/map URI and optional byte range via EXT-X-PRELOAD-HINT; TYPE must be PART or MAP, at most one hint per TYPE is allowed and PART/MAP hints are fetched ahead (MAP as init prefetch)."},
	{"EXT-X-DATERANGE", "HLS tag describing timed metadata (ads, SCTE-35, chapters) with START/END/DURATION and X- attributes."},
	{"EXT-X-PROGRAM-DATE-TIME", "HLS tag mapping a media segment to wall-clock UTC; used for live latency estimates and timeline alignment."},
	{"EXT-X-BYTERANGE", "HLS tag fetching only a byte range of a resource (also used by I-frame playlists and shared segments)."},
	{"EXT-X-I-FRAMES-ONLY", "HLS media playlist containing only I-frame (keyframe) segments for trick-play/scrubbing."},
	{"EXT-X-MEDIA", "HLS master tag declaring alternative renditions (AUDIO, VIDEO, SUBTITLES, CLOSED-CAPTIONS)."},
	{"EXT-X-SESSION-KEY", "HLS master tag advertising encryption keys before the media playlist is loaded."},
	{"EXT-X-DEFINE", "HLS variable substitution tag: defines {$variables} (RFC 8216bis syntax), imports from master or reads QUERYPARAM from the URL."},
	{"EXT-X-SKIP", "HLS playlist delta update: skips a range of already-known segments (SKIPPED-SEGMENTS) and optionally lists RECENTLY-REMOVED-DATERANGES."},
	{"_HLS_skip", "LL-HLS delivery directive requesting Playlist Delta Updates: YES (segments only) or v2 (also skips old EXT-X-DATERANGE tags when CAN-SKIP-DATERANGES=YES)."},
	{"I-frame playlists", "HLS EXT-X-I-FRAME-STREAM-INF playlists holding short keyframe-only segments, probed as iframe variants."},
	{"Init section", "Initialization segment (fMP4 moov / HLS EXT-X-MAP / DASH initialization) required to interpret fragmented media."},
	{"Byte range", "HTTP Range request fetching a slice of a resource; common for DASH SegmentBase and HLS BYTERANGE."},
	// Streaming metrics / analysis
	{"ABR", "Adaptive Bitrate: player switches between renditions of a ladder according to available bandwidth and buffer."},
	{"ABR ladder", "Set of renditions offered for adaptive switching, usually increasing in resolution, frame rate and bandwidth."},
	{"Declared bandwidth", "BANDWIDTH / Representation@bandwidth announced by the manifest (bits/s) for a rendition."},
	{"Declared", "Declared value announced by the manifest (bandwidth, resolution, frame rate, codec string)."},
	{"Measured", "Value observed by probing the actual bitstream/segments (codec, resolution, FPS, bitrate)."},
	{"Measured bitrate", "Actual media bitrate computed from downloaded segment bytes × 8 / media duration (bits/s)."},
	{"Measured/declared", "Ratio between measured media bitrate and declared bandwidth; highlights under-declared or over-provisioned manifests."},
	{"Throughput", "Observed network transfer rate during probing (bytes/s), shown as current/average/peak."},
	{"TTFB", "Time To First Byte: delay from request start until the first response byte arrives."},
	{"P95", "95th percentile: 95% of samples are below this value; useful for tail latency spikes."},
	{"p50", "Median (50th percentile) of a metric such as TTFB."},
	{"Latency", "Live edge delay estimated from EXT-X-PROGRAM-DATE-TIME and hold-back values."},
	{"Health", "Composite score of validation checks: errors and warnings reduce the score; 100 means all checks passed."},
	{"GOP", "Group of Pictures: interval between keyframes; consistent GOP alignment helps clean ABR switching."},
	{"Keyframe interval", "Maximum time between random-access pictures (IDR/IRAP) in measured video samples."},
	{"keyframe", "Random-access picture (IDR/IRAP/CRA) needed for decoding and for segment/part switching."},
	{"IDR", "Instantaneous Decoding Refresh: H.264/H.265 keyframe that resets references so decoding can start cleanly."},
	{"CRA", "Clean Random Access picture in HEVC: random-access point that may still reference earlier pictures."},
	{"B-frames", "Bidirectional predicted frames using past and future references; they add decode/reorder latency (PTS vs DTS)."},
	{"FPS", "Frames per second measured from media sample durations/timestamps."},
	{"Codec", "Compression format of a track (H.264/AVC, H.265/HEVC, AV1, VP9, AAC, AC-3, ...), identified from codec strings and bitstream headers."},
	{"HDR", "High Dynamic Range video (PQ/HLG transfer with wide colour primaries), reported from bitstream/container metadata."},
	{"SDR", "Standard Dynamic Range video (typically BT.709 transfer/gamut)."},
	{"10-bit", "Bit depth of 10 bits per colour component (higher precision, required for HDR10/HLG)."},
	{"Res", "Resolution: picture size in pixels (width × height) from the manifest or decoded bitstream."},
	{"Decl", "Declared bandwidth: peak bitrate announced by the manifest for this rendition (bits/s)."},
	{"Meas", "Measured bitrate: media bitrate computed from downloaded segment bytes / media duration."},
	{"Ratio", "Measured/declared ratio: measured media bitrate divided by declared bandwidth."},
	{"KF", "Keyframe interval (KF): maximum time between keyframes/GOP starts observed in segment samples (seconds)."},
	// Containers / codecs / media
	{"fMP4", "Fragmented MP4 / ISO BMFF (CMAF): init moov plus moof/mdat fragments carrying samples."},
	{"CMAF", "Common Media Application Format: standardized fMP4 packaging shared by HLS and DASH."},
	{"MPEG-TS", "MPEG-2 Transport Stream: 188-byte packets with PAT/PMT/PES carrying H.264/H.265/AAC/AC-3 etc."},
	{"WebM", "Matroska/WebM container with EBML/Tracks/Cues/Clusters; commonly VP8/VP9/AV1 + Opus/Vorbis."},
	{"H.264", "H.264/AVC video codec (codec string avc1.PPCCLL); SPS gives resolution, profile, level, FPS and colour."},
	{"H.265", "H.265/HEVC video codec (hvc1/hev1); VPS/SPS/PPS and profile-tier-level give capabilities."},
	{"HEVC", "High Efficiency Video Coding (H.265); HEVC Main/Main 10 profiles, IRAP keyframes and HDR support."},
	{"AV1", "AOMedia Video 1 codec (av01) described by the AV1C configuration record and sequence header."},
	{"VP9", "Google VP9 codec (vp09) described by the vpcC configuration record/WebM CodecPrivate."},
	{"AAC", "Advanced Audio Coding (mp4a.40.x); AudioSpecificConfig identifies object type (LC/HE-AAC), sample rate and channels."},
	{"AC-3", "Dolby Digital audio codec (ac-3); frame headers carry sample rate, channel layout and bitrate."},
	{"E-AC-3", "Dolby Digital Plus (ec-3): enhanced AC-3 used in HLS/DASH audio renditions."},
	{"Opus", "Opus audio codec (OpusHead); common with WebM/VP9/AV1 in DASH."},
	{"Vorbis", "Vorbis audio codec (Xiph-laced headers) commonly paired with VP8/VP9 in WebM."},
	{"WebVTT", "Web Video Text Tracks: subtitle/caption format used by HLS and DASH sidecar files."},
	{"TTML", "Timed Text Markup Language: XML subtitle format (DASH stpp sidecar)."},
	{"ID3", "ID3 metadata tag (often carrying timed metadata in HLS audio/TS segments)."},
	{"SCTE-35", "ANSI/SCTE 35 signalling for ad insertion/cue points, carried in TS or DASH events; splice_info_section validation covers table_id, section_length, CRC_32, command structure and descriptor framing."},
	{"CEA-608", "Closed captions embedded in H.264 SEI user data (CEA-608/708)."},
	{"CMAF chunk", "Progressive CMAF chunk streamed before a complete segment to cut latency in LL-DASH."},
	{"thumbnail_tile", "DASH-IF EssentialProperty describing a thumbnail sprite grid (COLSxROWS) in an image representation."},
	{"sprite", "Thumbnail sprite sheet: a single image containing a grid of video preview frames (tiles)."},
	{"tile", "One frame/cell cut out from a thumbnail sprite grid and rendered individually in the preview tab."},
	{"Truecolor", "24-bit RGB terminal colour (SGR 38;2;r;g;b / 48;2) used to render preview frames with half-block cells."},
	{"Half-block", "Terminal rendering technique using ▀ with foreground/background colours to draw two vertical pixels per cell."},
	// Security / DRM
	{"Encryption", "Content protection applied to segments/samples (AES, SAMPLE-AES, CENC/DRM); decrypted for analysis only when keys are available."},
	{"AES-128", "HLS AES-128-CBC full-segment encryption using a key fetched from EXT-X-KEY."},
	{"AES-256", "HLS AES-256-CBC/CTR encryption with a 256-bit key."},
	{"CENC", "ISO Common Encryption (ISO/IEC 23001-7): cenc/cens (AES-CTR) and cbc1/cbcs (AES-CBC) sample schemes signaled by sinf/tenc/senc boxes."},
	{"cens", "CENC pattern AES-CTR scheme with crypt/skip block pattern (low-power sample encryption)."},
	{"cbc1", "CENC AES-CBC scheme with per-sample IVs and full/subsample encryption."},
	{"cbcs", "CENC AES-CBC pattern scheme (1:9 crypt/skip blocks, constant IV) widely used by HLS FairPlay/PlayReady/Widevine."},
	{"ClearKey", "W3C EME ClearKey: simple JSON key delivery (clearkey:Laurl or --key) used for testing and W3C streams."},
	{"Widevine", "Google DRM system (edef8ba9-...); encrypted media needs a CDM/license and is only detected/reported unless a key is supplied."},
	{"PlayReady", "Microsoft DRM system (9a04f079-...); detected via ContentProtection/PSSH, not decrypted without keys."},
	{"FairPlay", "Apple DRM system (94ce86fb-...); HLS SAMPLE-AES with non-identity KEYFORMAT is detected and reported, not decrypted."},
	{"SAMPLE-AES", "HLS sample-level encryption: MPEG-TS (H.264/HEVC 1:9 pattern + AAC/AC-3 payload) or fMP4/CENC; decrypted when identity key is present."},
	{"DRM", "Digital Rights Management: content protection system with license/key exchange (Widevine, PlayReady, FairPlay, ClearKey)."},
	{"PSSH", "Protection System Specific Header box carrying DRM initialization data (KID, system ID, license info)."},
	{"KEYFORMAT", "HLS EXT-X-KEY attribute identifying the key system (identity = raw key file; others = DRM systems)."},
	{"Laurl", "ClearKey license URL (clearkey:Laurl) where LiveProbe POSTs KIDs to obtain raw keys."},
	// LCEVC and advanced video
	{"LCEVC", "Low Complexity Enhancement Video Coding (MPEG-5 Part 2): enhancement layer combined with a base AVC/HEVC/AV1 stream."},
	{"lvcC", "LCEVC Configuration Box (ISO/IEC 14496-15 §13.3.3): profile/level, chroma, bit depth, output size and parameter-set NAL arrays."},
	{"SEI", "Supplemental Enhancement Information NAL message in H.264/HEVC (carries captions, HDR, LCEVC signalling etc.)."},
	{"T.35", "ITU-T T.35 SEI user-data wrapper used to signal LCEVC (country code 0xB4 / 0x0050) in H.264/HEVC."},
	{"LCEVC SEI", "In-band LCEVC signalling inside H.264/HEVC SEI, explaining why base resolution can differ from the enhanced output."},
	{"Enhancement layer", "Additional LCEVC residual/upscaling layer decoded together with the base video to produce the real output picture."},
	{"JPEG", "Image compression format used by DASH thumbnail_tile sprites and HLS image segments; parsed natively from SOF markers."},
	{"PNG", "Portable Network Graphics image format with IHDR dimensions/bit depth; previewable in the terminal."},
	// Preview / interaction
	{"preview", "Terminal preview of captured image/thumbnail frames (DASH image AdaptationSets, HLS image segments) rendered natively."},
	{"tooltip", "Contextual explanation shown when hovering a technical term or by pressing i for the glossary."},
}

var glossaryMap = map[string]string{}

func init() {
	for _, e := range glossaryEntries {
		glossaryMap[strings.ToLower(e.Term)] = e.Def
	}
	sort.SliceStable(glossaryEntries, func(i, j int) bool {
		if len(glossaryEntries[i].Term) != len(glossaryEntries[j].Term) {
			return len(glossaryEntries[i].Term) > len(glossaryEntries[j].Term)
		}
		return glossaryEntries[i].Term < glossaryEntries[j].Term
	})
}

func glossaryDef(term string) string {
	if d, ok := glossaryMap[strings.ToLower(strings.TrimSpace(term))]; ok {
		return d
	}
	return ""
}

func isGlossaryWordByte(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b == '_'
}

func glossaryBoundary(plain string, idx, n int, term string) bool {
	if n <= 0 || idx < 0 || idx+n > len(plain) {
		return false
	}
	if isGlossaryWordByte(term[0]) && idx > 0 && isGlossaryWordByte(plain[idx-1]) {
		return false
	}
	last := term[len(term)-1]
	if isGlossaryWordByte(last) && idx+n < len(plain) && isGlossaryWordByte(plain[idx+n]) {
		return false
	}
	return true
}

func (m *Model) coveredByHit(x, y, w int) bool {
	for i := range m.hits {
		h := &m.hits[i]
		if y >= h.Y && y < h.Y+h.H && x < h.X+h.W && x+w > h.X {
			return true
		}
	}
	return false
}

// registerGlossaryHits scans the rendered view for known technical terms and
// adds hover-tooltip hotspots where no clickable hotspot already covers them.
func (m *Model) registerGlossaryHits(out string) {
	if m.width <= 0 {
		return
	}
	lines := strings.Split(out, "\n")
	for y, line := range lines {
		if y == m.height-1 { // footer hints/tooltip line
			continue
		}
		plain := ansi.Strip(line)
		if strings.TrimSpace(plain) == "" {
			continue
		}
		low := strings.ToLower(plain)
		used := make([]bool, len(plain))
		for _, e := range glossaryEntries {
			termLow := strings.ToLower(e.Term)
			from := 0
			for {
				idx := strings.Index(low[from:], termLow)
				if idx < 0 {
					break
				}
				idx += from
				from = idx + len(termLow)
				if !glossaryBoundary(plain, idx, len(termLow), e.Term) {
					continue
				}
				overlap := false
				for k := idx; k < idx+len(termLow); k++ {
					if used[k] {
						overlap = true
						break
					}
				}
				if overlap {
					continue
				}
				for k := idx; k < idx+len(termLow); k++ {
					used[k] = true
				}
				x := ansi.StringWidth(plain[:idx])
				w := ansi.StringWidth(plain[idx : idx+len(termLow)])
				if x+w > m.width || x < 0 {
					continue
				}
				if m.coveredByHit(x, y, w) {
					continue
				}
				id := "tip:glossary:" + strconv.Itoa(y) + ":" + strconv.Itoa(idx)
				m.addHit(id, "tip", x, y, w, 1, e.Term+" — "+e.Def)
			}
		}
	}
}

func (m *Model) contextGlossaryTerms() []string {
	switch m.tab {
	case tabOverview:
		return []string{"HLS", "LL-HLS", "DASH", "LL-DASH", "ABR", "Health", "Throughput", "TTFB", "Latency", "B-frames", "Keyframe interval", "Encryption"}
	case tabVariants:
		terms := []string{"Variant", "Declared bandwidth", "Measured bitrate", "Codec", "FPS", "HDR", "B-frames", "keyframe", "TTFB", "Throughput"}
		if len(m.snap.Variants) > 0 {
			v := m.snap.Variants[clamp(m.cursor[tabVariants], 0, len(m.snap.Variants)-1)]
			if v.Declared.Mime != "" {
				terms = append(terms, "fMP4", "MPEG-TS", "Codec", "AES-128", "SAMPLE-AES", "CENC", "DRM")
			}
		}
		return terms
	case tabABR:
		return []string{"ABR", "ABR ladder", "Declared bandwidth", "Measured bitrate", "Measured/declared", "Keyframe interval", "GOP", "B-frames", "Throughput", "HDR"}
	case tabSegments:
		return []string{"Init section", "MPEG-TS", "fMP4", "CMAF", "EXT-X-PART", "EXT-X-PREFETCH", "keyframe", "IDR", "B-frames", "Encryption", "CENC", "cbcs", "SAMPLE-AES", "TTFB", "Byte range"}
	case tabPreview:
		return []string{"preview", "thumbnail_tile", "sprite", "tile", "Half-block", "Truecolor", "JPEG", "LCEVC"}
	case tabManifest:
		return []string{"MPD", "MPD Patch", "xlink", "ContentSteering", "SegmentTemplate", "SegmentTimeline", "SegmentBase", "sidx", "EventStream", "EXT-X-KEY", "EXT-X-MAP", "EXT-X-PART", "EXT-X-DEFINE", "LL-HLS", "LHLS", "DASH descriptors", "Interstitials", "Preload Date Range", "Label", "Subset"}
	case tabConformance:
		return []string{"Conformance", "HLS validation", "MPD validation", "RFC 8216bis", "DASH-IF IOP", "HLS", "DASH", "ABR", "Health", "LCEVC", "ContentSteering", "CENC"}
	case tabIssues:
		terms := []string{"Health", "CENC", "DRM", "LL-HLS", "ABR", "GOP", "Keyframe interval", "Codec"}
		issues := m.filteredIssues()
		if len(issues) > 0 {
			is := issues[clamp(m.cursor[tabIssues], 0, len(issues)-1)]
			switch is.Code {
			case "codec-mismatch":
				terms = append([]string{"Codec"}, terms...)
			case "resolution-mismatch":
				terms = append([]string{"LCEVC", "HDR"}, terms...)
			default:
				if strings.HasPrefix(is.Code, "hls-spec-") || is.Code == "llhls-holdback" || is.Code == "llhls-partinf" || is.Code == "hls-holdback" {
					terms = append([]string{"HLS validation", "RFC 8216bis"}, terms...)
				}
				if strings.HasPrefix(is.Code, "dash-spec-") {
					terms = append([]string{"MPD validation", "DASH-IF IOP"}, terms...)
				}
				if is.Code == "hls-spec-interstitial" || is.Code == "hls-spec-preload" || is.Code == "interstitial-asset-list" || is.Code == "interstitial-preload" {
					terms = append([]string{"Interstitials", "X-ASSET-LIST", "Preload Date Range", "HLS validation"}, terms...)
				}
				if is.Code == "dash-spec-mpd-xsd" || strings.HasPrefix(is.Code, "dash-spec-mpd-xsd-") {
					terms = append([]string{"MPD XSD", "MPD validation"}, terms...)
				}
				if is.Code == "dash-spec-dash-profile" {
					terms = append([]string{"ISO DASH profiles", "MPD validation"}, terms...)
				}
				if is.Code == "dash-spec-cmaf-profile" {
					terms = append([]string{"CMAF profile", "MPD validation"}, terms...)
				}
				if is.Code == "cmaf-brand" {
					terms = append([]string{"CMAF profile", "MPD validation"}, terms...)
				}
				if is.Code == "cmaf-sidx" {
					terms = append([]string{"CMAF profile", "sidx", "MPD validation"}, terms...)
				}
				if is.Code == "dash-spec-hbbtv-profile" {
					terms = append([]string{"HbbTV", "MPD validation"}, terms...)
				}
				if is.Code == "dash-spec-dvb-profile" {
					terms = append([]string{"DVB-DASH", "MPD validation"}, terms...)
				}
				if is.Code == "dash-spec-cta-wave-profile" {
					terms = append([]string{"CTA WAVE", "MPD validation"}, terms...)
				}
			case "keyframe-start", "part-independent":
				terms = append([]string{"IDR", "keyframe"}, terms...)
			case "timeline-gap", "timeline-overlap", "duration-mismatch":
				terms = append([]string{"GOP", "Keyframe interval"}, terms...)
			}
		}
		return terms
	}
	return []string{"HLS", "DASH", "ABR"}
}

func dedupeTerms(terms []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, t := range terms {
		k := strings.ToLower(strings.TrimSpace(t))
		if k == "" || seen[k] {
			continue
		}
		if glossaryDef(t) == "" {
			continue
		}
		seen[k] = true
		out = append(out, t)
	}
	return out
}

func (m *Model) buildGlossaryModal() *modalState {
	width := m.width - 4
	title := "Glossary & tooltips"
	ms := &modalState{title: title}
	add := func(lines ...string) { ms.lines = append(ms.lines, lines...) }
	add("")
	add(" " + stDim.Render("Hover technical terms/controls to see tooltips. Press ") + stTitle.Render("i") + stDim.Render(" from any dashboard tab for this reference."))
	add(" " + stFaint.Render("Current context: "+tabNames[m.tab]+" · selected row "+fmt.Sprintf("%d", m.cursor[m.tab]+1)))
	add("")
	ctxTerms := dedupeTerms(m.contextGlossaryTerms())
	if len(ctxTerms) > 0 {
		add(rule(width, "CONTEXT · "+strings.ToUpper(tabNames[m.tab])))
		for _, t := range ctxTerms {
			add("  " + stAccent.Render(t))
			for _, l := range wrapPlain(glossaryDef(t), width-4, "    ") {
				add(stDim.Render(l))
			}
		}
		add("")
	}
	add(rule(width, "ALL TERMS"))
	all := append([]glossaryEntry(nil), glossaryEntries...)
	sort.Slice(all, func(i, j int) bool { return strings.ToLower(all[i].Term) < strings.ToLower(all[j].Term) })
	for _, e := range all {
		if strings.EqualFold(e.Term, "tenant") { // ignore reserved filler entries
			continue
		}
		add("  " + stTitle.Render(e.Term))
		for _, l := range wrapPlain(e.Def, width-4, "    ") {
			add(stFaint.Render(l))
		}
	}
	return ms
}

var _ = fmt.Sprintf
