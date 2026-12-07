package main_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestWasmBuild(t *testing.T) {
	outPath := filepath.Join(t.TempDir(), "plugin.wasm")
	cmd := exec.Command("go", "build", "-buildmode=c-shared", "-o", outPath, ".")
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("wasm build failed: %v\n%s", err, string(out))
	}

	data, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read wasm output: %v", err)
	}
	if len(data) < 4 {
		t.Fatalf("wasm binary too small: %d bytes", len(data))
	}
	magic := []byte{0x00, 'a', 's', 'm'}
	if !bytes.Equal(data[:4], magic) {
		t.Fatalf("invalid wasm magic header: got %x, want %x", data[:4], magic)
	}
}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}

	var manifest struct {
		ID        string `json:"id"`
		Version   string `json:"version"`
		Kind      string `json:"kind"`
		Publisher string `json:"publisher"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}

	if manifest.ID != "telegram-bot" {
		t.Errorf("manifest.id = %q, want %q", manifest.ID, "telegram-bot")
	}
	if manifest.Version == "" {
		t.Error("manifest.version must not be empty")
	}
	if manifest.Kind != "plugin" {
		t.Errorf("manifest.kind = %q, want %q", manifest.Kind, "plugin")
	}
	if manifest.Publisher != "urmail-official" {
		t.Errorf("manifest.publisher = %q, want %q", manifest.Publisher, "urmail-official")
	}
}

func TestI18nConsistency(t *testing.T) {
	enPath := filepath.Join("i18n", "en.json")
	zhPath := filepath.Join("i18n", "zh-CN.json")

	enData, enErr := os.ReadFile(enPath)
	zhData, zhErr := os.ReadFile(zhPath)
	if os.IsNotExist(enErr) && os.IsNotExist(zhErr) {
		t.Skip("no i18n locale files present")
	}
	if enErr != nil {
		t.Fatalf("read %s: %v", enPath, enErr)
	}
	if zhErr != nil {
		t.Fatalf("read %s: %v", zhPath, zhErr)
	}

	var enMap map[string]string
	if err := json.Unmarshal(enData, &enMap); err != nil {
		t.Fatalf("parse %s: %v", enPath, err)
	}
	var zhMap map[string]string
	if err := json.Unmarshal(zhData, &zhMap); err != nil {
		t.Fatalf("parse %s: %v", zhPath, err)
	}

	for k, v := range enMap {
		if v == "" {
			t.Errorf("%s: empty value for key %q", enPath, k)
		}
		if _, ok := zhMap[k]; !ok {
			t.Errorf("%s: missing key %q present in %s", zhPath, k, enPath)
		}
	}
	for k, v := range zhMap {
		if v == "" {
			t.Errorf("%s: empty value for key %q", zhPath, k)
		}
		if _, ok := enMap[k]; !ok {
			t.Errorf("%s: missing key %q present in %s", enPath, k, zhPath)
		}
	}
}
