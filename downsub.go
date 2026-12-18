package main

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/md5"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

// Constants and protocol taken from downsub.com's public web bundle.
const (
	dsInfoAPI     = "https://get.downsub.com/"
	dsSubAPI      = "https://subtitle.downsub.com/srt/"
	dsQueueAPI    = "https://queue.downsub.com/enqueue"
	dsPassphrase  = "zthxw34cdp6wfyxmpad38v52t3hsz6c5"
	dsQueueSecret = "154dc8a7eaaa4f715aadc84d5fa32e9bc2ee65ddd9466066823ce282f63cc29c"
	dsUserAgent   = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/131.0 Safari/537.36"
	dsMaxWait     = 2 * time.Minute
)

type dsTrack struct {
	Name     string `json:"name"`
	URL      string `json:"url"`
	Language string `json:"language"`
	Type     string `json:"type"`
	Code     string `json:"code"`
}

type dsInfo struct {
	State     int       `json:"state"`
	Title     string    `json:"title"`
	ErrorCode string    `json:"errorCode"`
	Subtitles []dsTrack `json:"subtitles"`
	AutoTrans []dsTrack `json:"subtitlesAutoTrans"`
}

type dsPick struct {
	lang  string
	track dsTrack
	note  string
	queue bool
}

var dsClient = &http.Client{Timeout: 90 * time.Second}

func dsFetch(ctx context.Context, videoURL string) (*dsInfo, error) {
	inner, err := dsEncode(videoURL, dsPassphrase)
	if err != nil {
		return nil, err
	}
	data, err := dsEncode(inner, videoURL)
	if err != nil {
		return nil, err
	}
	// The site's axios sends a JSON body despite the form content type.
	body, _ := json.Marshal(map[string]string{"url": videoURL, "data": data})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dsInfoAPI, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	dsHeaders(req)

	resp, err := dsClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("downsub injoignable : %w", err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downsub a répondu %s", resp.Status)
	}
	var info dsInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil, fmt.Errorf("réponse downsub illisible : %w", err)
	}
	if info.State != 1 && info.State != 2 {
		msg := info.ErrorCode
		if msg == "" {
			msg = "état " + strconv.Itoa(info.State)
		}
		return nil, fmt.Errorf("downsub n'a pas pu lire la vidéo (%s)", msg)
	}
	return &info, nil
}

// dsPickTracks mirrors pickSubs: real subtitles first, then YouTube's
// auto-generated track in that language, then downsub's translations.
func dsPickTracks(info *dsInfo, langs []string, allowAuto bool) (picked []dsPick, missing []string) {
	for _, lang := range langs {
		if t, ok := dsFind(info.Subtitles, lang, false); ok {
			picked = append(picked, dsPick{lang: lang, track: t, note: "manuels, via downsub"})
			continue
		}
		if allowAuto {
			if t, ok := dsFind(info.Subtitles, lang, true); ok {
				picked = append(picked, dsPick{lang: lang, track: t, note: "auto-générés, via downsub"})
				continue
			}
			if t, ok := dsFind(info.AutoTrans, lang, true); ok {
				picked = append(picked, dsPick{lang: lang, track: t, note: "auto-traduits, via downsub", queue: true})
				continue
			}
		}
		missing = append(missing, lang)
	}
	return picked, missing
}

func dsFind(tracks []dsTrack, lang string, auto bool) (dsTrack, bool) {
	isAuto := func(t dsTrack) bool {
		return strings.HasSuffix(t.Code, "_auto") || t.Type == "youtube_auto"
	}
	var variant *dsTrack
	for i, t := range tracks {
		if isAuto(t) != auto {
			continue
		}
		code := strings.TrimSuffix(t.Language, "_auto")
		if strings.EqualFold(code, lang) {
			return t, true
		}
		if variant == nil && strings.EqualFold(baseLang(code), lang) {
			variant = &tracks[i]
		}
	}
	if variant != nil {
		return *variant, true
	}
	return dsTrack{}, false
}

func dsDownload(ctx context.Context, p dsPick, dest string) error {
	if p.queue {
		if err := dsWaitQueue(ctx); err != nil {
			return err
		}
	}
	u := dsSubAPI + p.track.URL + "/?title=" + url.QueryEscape(p.track.Name)

	var lastErr error
	for attempt := 0; attempt < 3; attempt++ {
		if attempt > 0 {
			if err := sleepCtx(ctx, 10*time.Second); err != nil {
				return err
			}
		}
		data, err := dsGet(ctx, u)
		if err == nil {
			return os.WriteFile(dest, data, 0o644)
		}
		lastErr = err
	}
	return lastErr
}

func dsGet(ctx context.Context, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	dsHeaders(req)
	resp, err := dsClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("downsub a répondu %s", resp.Status)
	}
	if !bytes.Contains(data, []byte("-->")) {
		return nil, errors.New("downsub a renvoyé un fichier vide")
	}
	return data, nil
}

// dsWaitQueue takes a slot in downsub's download queue like the website does
// for translated tracks, then waits the time it asks for.
func dsWaitQueue(ctx context.Context) error {
	ts := strconv.FormatInt(time.Now().UnixMilli(), 10)
	nonce := randHex(12)
	mac := hmac.New(sha256.New, []byte(dsQueueSecret))
	mac.Write([]byte(ts + "." + nonce))

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, dsQueueAPI, nil)
	if err != nil {
		return err
	}
	dsHeaders(req)
	req.Header.Set("x-queue-timestamp", ts)
	req.Header.Set("x-queue-nonce", nonce)
	req.Header.Set("x-queue-signature", hex.EncodeToString(mac.Sum(nil)))

	resp, err := dsClient.Do(req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var q struct {
		WaitSeconds float64 `json:"waitSeconds"`
		Position    int     `json:"position"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&q) != nil {
		return nil
	}
	wait := time.Duration(q.WaitSeconds * float64(time.Second))
	if wait <= 0 {
		return nil
	}
	wait = min(wait, dsMaxWait)
	fmt.Printf("  file d'attente downsub : position %d, ~%ds\n", max(q.Position, 1), int(wait.Seconds()+0.5))
	return sleepCtx(ctx, wait)
}

func dsHeaders(req *http.Request) {
	req.Header.Set("User-Agent", dsUserAgent)
	req.Header.Set("Origin", "https://downsub.com")
	req.Header.Set("Referer", "https://downsub.com/")
	req.Header.Set("Accept", "application/json, text/plain, */*")
}

// dsEncode reproduces CryptoJS.AES.encrypt(JSON.stringify(v), pass) with the
// site's {ct,iv,s} JSON format, then its base64 tweak (JS String.replace only
// touches the first match, hence Replace(..., 1)).
func dsEncode(v any, pass string) (string, error) {
	plain, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	salt := make([]byte, 8)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	key, iv := evpBytesToKey([]byte(pass), salt)
	pad := aes.BlockSize - len(plain)%aes.BlockSize
	plain = append(plain, bytes.Repeat([]byte{byte(pad)}, pad)...)
	block, err := aes.NewCipher(key)
	if err != nil {
		return "", err
	}
	ct := make([]byte, len(plain))
	cipher.NewCBCEncrypter(block, iv).CryptBlocks(ct, plain)

	env, _ := json.Marshal(map[string]string{
		"ct": base64.StdEncoding.EncodeToString(ct),
		"iv": hex.EncodeToString(iv),
		"s":  hex.EncodeToString(salt),
	})
	s := base64.StdEncoding.EncodeToString(env)
	s = strings.Replace(s, "+", "-", 1)
	s = strings.Replace(s, "/", "_", 1)
	s = strings.Replace(s, "=", "", 1)
	return s, nil
}

func evpBytesToKey(pass, salt []byte) (key, iv []byte) {
	var out, prev []byte
	for len(out) < 48 {
		h := md5.New()
		h.Write(prev)
		h.Write(pass)
		h.Write(salt)
		prev = h.Sum(nil)
		out = append(out, prev...)
	}
	return out[:32], out[32:48]
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
