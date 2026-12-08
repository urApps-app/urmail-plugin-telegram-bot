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
		ID           string `json:"id"`
		Version      string `json:"version"`
		Kind         string `json:"kind"`
		Publisher    string `json:"publisher"`
		NavPlacement string `json:"nav_placement"`
		I18n         map[string]struct {
			Name        string `json:"name"`
			Description string `json:"description"`
			Readme      string `json:"readme"`
		} `json:"i18n"`
		HomeWidgets []struct {
			ID             string          `json:"id"`
			DefaultEnabled *bool           `json:"default_enabled"`
			ConfigSchema   json.RawMessage `json:"config_schema"`
		} `json:"home_widgets"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}

	if manifest.ID != "telegram-bot" {
		t.Errorf("manifest.id = %q, want %q", manifest.ID, "telegram-bot")
	}
	if manifest.Version != "2.6.0" {
		t.Errorf("manifest.version = %q, want %q", manifest.Version, "2.6.0")
	}
	for _, loc := range []string{"zh-CN", "en"} {
		meta, ok := manifest.I18n[loc]
		if !ok {
			t.Errorf("manifest.i18n missing locale %q", loc)
			continue
		}
		if meta.Name == "" || meta.Description == "" || meta.Readme == "" {
			t.Errorf("manifest.i18n[%q] has empty field(s): %+v", loc, meta)
		}
	}
	if manifest.Kind != "plugin" {
		t.Errorf("manifest.kind = %q, want %q", manifest.Kind, "plugin")
	}
	if manifest.Publisher != "urmail-official" {
		t.Errorf("manifest.publisher = %q, want %q", manifest.Publisher, "urmail-official")
	}
	if manifest.NavPlacement != "settings_only" {
		t.Errorf("manifest.nav_placement = %q, want %q", manifest.NavPlacement, "settings_only")
	}
	if len(manifest.HomeWidgets) == 0 || manifest.HomeWidgets[0].ID != "telegram_link_status" {
		t.Fatalf("expected telegram_link_status home_widget, got %+v", manifest.HomeWidgets)
	}
	if manifest.HomeWidgets[0].DefaultEnabled == nil || !*manifest.HomeWidgets[0].DefaultEnabled {
		t.Errorf("expected home_widgets[0].default_enabled = true")
	}
	if len(manifest.HomeWidgets[0].ConfigSchema) == 0 {
		t.Errorf("expected home_widgets[0].config_schema to be non-empty")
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

	requiredKeys := []string{
		"plugin.telegram.action.test",
		"plugin.telegram.action.test.failed",
		"plugin.telegram.action.test.missing_token",
		"plugin.telegram.action.test.ok",
		"plugin.telegram.action.test.webhook_failed",
		"plugin.telegram_bot.slot.app",
		"plugin.telegram-bot.widget.title",
		"plugin.telegram-bot.widget.hide_when_linked",
		"plugin.telegram-bot.widget.badge.connected",
		"plugin.telegram-bot.widget.badge.unlinked",
		"plugin.telegram-bot.widget.badge.unconfigured",
		"plugin.telegram-bot.widget.empty.title",
		"plugin.telegram-bot.widget.empty.description",
		"plugin.telegram-bot.widget.empty.unconfigured_title",
		"plugin.telegram-bot.widget.empty.unconfigured_desc",
		"plugin.telegram-bot.widget.empty.action",
		"plugin.telegram-bot.widget.item.bot",
		"plugin.telegram-bot.widget.item.bot_handle",
		"plugin.telegram-bot.widget.item.bot_active",
		"plugin.telegram-bot.widget.item.account",
		"plugin.telegram-bot.widget.item.account_handle",
		"plugin.telegram-bot.widget.item.account_chat_id",
		"plugin.telegram-bot.widget.item.notifications",
		"plugin.telegram-bot.widget.item.notifications_on",
		"plugin.telegram-bot.widget.item.notifications_paused",
		"plugin.telegram-bot.widget.action.manage",
	}
	for _, k := range requiredKeys {
		if enMap[k] == "" {
			t.Errorf("%s: missing required key %q", enPath, k)
		}
		if zhMap[k] == "" {
			t.Errorf("%s: missing required key %q", zhPath, k)
		}
	}
}
