// Package tts synthesises speech offline: Piper (neural voices) when
// installed, eSpeak NG otherwise. Output is 8 kHz mono PCM16 for the vocoder.
package tts

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"sixtopia.net/mmdvm-dmr/internal/audio"
)

// Voice is one selectable voice.
type Voice struct {
	ID     string `json:"id"` // "piper:de_DE-thorsten-medium" or "espeak:de"
	Name   string `json:"name"`
	Engine string `json:"engine"` // piper | espeak
	Lang   string `json:"lang"`
}

// Engine finds the installed synthesisers.
type Engine struct {
	PiperBin  string // e.g. /usr/local/lib/piper/piper
	PiperDirs []string
	ESpeak    string // espeak-ng binary
}

// Default looks in the standard install locations.
func Default() *Engine {
	e := &Engine{PiperDirs: []string{"/usr/local/share/piper", "/var/lib/dmr-edge/piper", "/var/lib/dmr-hub/piper"}}
	for _, p := range []string{"/usr/local/lib/piper/piper", "/usr/local/bin/piper"} {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			e.PiperBin = p
			break
		}
	}
	if p, err := exec.LookPath("espeak-ng"); err == nil {
		e.ESpeak = p
	} else if p, err := exec.LookPath("espeak"); err == nil {
		e.ESpeak = p
	}
	return e
}

// Voices lists what can be used.
func (e *Engine) Voices() []Voice {
	var out []Voice
	if e.PiperBin != "" {
		for _, d := range e.PiperDirs {
			files, _ := filepath.Glob(filepath.Join(d, "*.onnx"))
			for _, f := range files {
				id := strings.TrimSuffix(filepath.Base(f), ".onnx")
				lang := strings.SplitN(id, "-", 2)[0]
				out = append(out, Voice{ID: "piper:" + id, Name: id + " (Piper)", Engine: "piper", Lang: lang})
			}
		}
	}
	if e.ESpeak != "" {
		for _, l := range []struct{ id, name string }{{"de", "Deutsch"}, {"en-gb", "English (UK)"}, {"en-us", "English (US)"}} {
			out = append(out, Voice{ID: "espeak:" + l.id, Name: l.name + " (eSpeak)", Engine: "espeak", Lang: l.id})
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Engine == "piper" && out[j].Engine != "piper" })
	return out
}

// Available reports whether any synthesiser is installed.
func (e *Engine) Available() bool { return len(e.Voices()) > 0 }

// ErrNoTTS means no synthesiser is installed.
var ErrNoTTS = errors.New("no text-to-speech engine installed (install piper or espeak-ng)")

// Speak synthesises text with the given voice (empty = first available).
func (e *Engine) Speak(ctx context.Context, text, voice string) ([]int16, error) {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, errors.New("empty text")
	}
	if len(text) > 2000 {
		return nil, errors.New("text too long (max 2000 characters)")
	}
	voices := e.Voices()
	if len(voices) == 0 {
		return nil, ErrNoTTS
	}
	v := voices[0]
	for _, x := range voices {
		if x.ID == voice {
			v = x
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var wav []byte
	var err error
	switch v.Engine {
	case "piper":
		wav, err = e.piper(ctx, text, strings.TrimPrefix(v.ID, "piper:"))
	default:
		wav, err = e.espeak(ctx, text, strings.TrimPrefix(v.ID, "espeak:"))
	}
	if err != nil {
		return nil, err
	}
	return audio.Decode(wav)
}

func (e *Engine) modelPath(id string) string {
	for _, d := range e.PiperDirs {
		p := filepath.Join(d, id+".onnx")
		if _, err := os.Stat(p); err == nil {
			return p
		}
	}
	return ""
}

func (e *Engine) piper(ctx context.Context, text, id string) ([]byte, error) {
	model := e.modelPath(id)
	if model == "" {
		return nil, fmt.Errorf("piper voice %s not found", id)
	}
	tmp, err := os.CreateTemp("", "tts-*.wav")
	if err != nil {
		return nil, err
	}
	tmp.Close()
	defer os.Remove(tmp.Name())
	cmd := exec.CommandContext(ctx, e.PiperBin, "--model", model, "--output_file", tmp.Name())
	cmd.Dir = filepath.Dir(e.PiperBin) // piper finds its espeak-ng-data and libraries next to the binary
	cmd.Env = append(os.Environ(), "LD_LIBRARY_PATH="+filepath.Dir(e.PiperBin))
	cmd.Stdin = strings.NewReader(text)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("piper: %v: %s", err, lastLine(stderr.String()))
	}
	return os.ReadFile(tmp.Name())
}

func (e *Engine) espeak(ctx context.Context, text, lang string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, e.ESpeak, "-v", lang, "-s", "150", "--stdout")
	cmd.Stdin = strings.NewReader(text)
	var out, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &stderr
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("espeak: %v: %s", err, lastLine(stderr.String()))
	}
	return out.Bytes(), nil
}

func lastLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = s[i+1:]
	}
	return s
}
