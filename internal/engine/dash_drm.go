package engine

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"liveprobe/internal/dash"
	"liveprobe/internal/model"
)

func normalizeKID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.ReplaceAll(s, "-", "")
	if len(s) != 32 {
		return ""
	}
	if _, err := hex.DecodeString(s); err != nil {
		return ""
	}
	return s
}

func decodeKeyBase64(s string) ([]byte, bool) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.RawURLEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.StdEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, true
		}
	}
	return nil, false
}

func clearKeyLicenseURL(rep dash.Representation) string {
	for _, cp := range rep.ContentProt {
		if cp.LicenseURL != "" && (cp.System == "ClearKey" || strings.Contains(strings.ToLower(cp.SchemeIDURI), "e2719d58") || strings.Contains(strings.ToLower(cp.SchemeIDURI), "1077efec")) {
			return cp.LicenseURL
		}
	}
	return ""
}

func clearKeyKIDs(rep dash.Representation, initMP4 interface{ KeyIDs() []string }) []string {
	set := map[string]bool{}
	var out []string
	add := func(k string) {
		if nk := normalizeKID(k); nk != "" && !set[nk] {
			set[nk] = true
			out = append(out, nk)
		}
	}
	if initMP4 != nil {
		for _, k := range initMP4.KeyIDs() {
			add(k)
		}
	}
	for _, cp := range rep.ContentProt {
		if cp.DefaultKID != "" {
			add(cp.DefaultKID)
		}
	}
	return out
}

type clearKeyResponse struct {
	Keys []struct {
		Kty string `json:"kty"`
		Kid string `json:"kid"`
		K   string `json:"k"`
	} `json:"keys"`
}

func (e *Engine) fetchClearKeyLicense(ctx context.Context, licenseURL string, kids []string) (map[string][]byte, error) {
	b64Kids := make([]string, 0, len(kids))
	for _, kid := range kids {
		kb, err := hex.DecodeString(kid)
		if err != nil {
			continue
		}
		b64Kids = append(b64Kids, base64.RawURLEncoding.EncodeToString(kb))
	}
	if len(b64Kids) == 0 {
		return nil, fmt.Errorf("no KIDs for ClearKey request")
	}
	payload, _ := json.Marshal(map[string]any{"kids": b64Kids, "type": "temporary"})
	cctx, cancel := context.WithTimeout(ctx, e.cfg.PlaylistTimeout)
	defer cancel()
	body, _, err := e.fetcher.PostJSON(cctx, licenseURL, payload, nil)
	if err != nil {
		return nil, err
	}
	var resp clearKeyResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("invalid ClearKey license JSON: %w", err)
	}
	keys := map[string][]byte{}
	for _, k := range resp.Keys {
		if k.Kty != "" && !strings.EqualFold(k.Kty, "oct") {
			continue
		}
		kidBytes, ok := decodeKeyBase64(k.Kid)
		if !ok {
			if kb, herr := hex.DecodeString(normalizeKID(k.Kid)); herr == nil {
				kidBytes, ok = kb, true
			}
		}
		key, kok := decodeKeyBase64(k.K)
		if !ok || !kok || (len(key) != 16 && len(key) != 24 && len(key) != 32) {
			continue
		}
		kid := hex.EncodeToString(kidBytes)
		keys[kid] = key
	}
	if len(keys) == 0 {
		return nil, fmt.Errorf("ClearKey license returned no usable keys")
	}
	return keys, nil
}

// attachDASHKeys resolves ClearKey/--key keys for an initialised encrypted
// representation and attaches them to a copy of the init data used by segment
// tasks.
func (ds *dashState) attachDASHKeys(ctx context.Context, e *Engine, dv *dashVariant) {
	if dv == nil || dv.initData == nil || dv.initData.MP4 == nil || len(dv.initData.MP4.KeyIDs()) == 0 {
		return
	}
	needed := clearKeyKIDs(dv.rep, dv.initData.MP4)
	if len(needed) == 0 {
		return
	}
	merged := map[string][]byte{}
	for k, v := range dv.initData.Keys {
		if nk := normalizeKID(k); nk != "" {
			merged[nk] = v
		}
	}
	for k, v := range e.cfg.Keys {
		if nk := normalizeKID(k); nk != "" {
			merged[nk] = v
		}
	}
	missing := make([]string, 0, len(needed))
	for _, kid := range needed {
		if len(merged[kid]) == 0 {
			missing = append(missing, kid)
		}
	}
	licenseURL := clearKeyLicenseURL(dv.rep)
	if len(missing) > 0 && licenseURL != "" && !dv.keysAttempted {
		dv.keysAttempted = true
		cacheKey := licenseURL + "|" + strings.Join(missing, ",")
		var keys map[string][]byte
		var err error
		ds.licenseMu.Lock()
		if ds.licenseCache != nil {
			keys = ds.licenseCache[cacheKey]
		}
		if len(keys) == 0 {
			keys, err = e.fetchClearKeyLicense(ctx, licenseURL, missing)
			if err == nil && len(keys) > 0 {
				if ds.licenseCache == nil {
					ds.licenseCache = map[string]map[string][]byte{}
				}
				ds.licenseCache[cacheKey] = keys
			}
		}
		ds.licenseMu.Unlock()
		if err != nil {
			e.mu.Lock()
			e.addIssueLocked(model.SevInfo, "clearkey-license", dv.vs.snap.ID, "latest",
				fmt.Sprintf("%s: ClearKey license request failed (%s): %v", dv.vs.snap.Name, shortURL(licenseURL), err))
			e.version++
			e.mu.Unlock()
		} else {
			for kid, key := range keys {
				merged[kid] = key
			}
			e.mu.Lock()
			e.setFeatureLocked("ClearKey keys", "yes", fmt.Sprintf("%d key(s) loaded from license", len(keys)))
			e.version++
			e.mu.Unlock()
		}
	}
	if len(merged) == 0 {
		return
	}
	cp := *dv.initData
	cp.Keys = merged
	dv.initData = &cp
}
