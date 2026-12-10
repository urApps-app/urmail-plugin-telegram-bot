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
	exports, err := parseWASMExports(data)
	if err != nil {
		t.Fatalf("parse wasm exports: %v", err)
	}
	for _, sym := range []string{"handle_http", "on_event", "on_tick", "on_action", "on_config_changed", "on_activate", "on_deactivate", "on_uninstall"} {
		if !exports[sym] {
			t.Errorf("compiled wasm missing required export %q", sym)
		}
	}
}

func parseWASMExports(raw []byte) (map[string]bool, error) {
	if len(raw) < 8 || !bytes.Equal(raw[:4], []byte("\x00asm")) {
		return nil, os.ErrInvalid
	}
	readULEB := func(pos int) (uint32, int, bool) {
		var val uint32
		var shift uint
		for pos < len(raw) && shift < 35 {
			b := raw[pos]
			pos++
			val |= uint32(b&0x7f) << shift
			if b&0x80 == 0 {
				return val, pos, true
			}
			shift += 7
		}
		return 0, pos, false
	}
	exports := make(map[string]bool)
	pos := 8
	for pos < len(raw) {
		secID := raw[pos]
		pos++
		secLen, nextPos, ok := readULEB(pos)
		if !ok {
			return nil, os.ErrInvalid
		}
		pos = nextPos
		end := pos + int(secLen)
		if end > len(raw) {
			return nil, os.ErrInvalid
		}
		if secID == 7 {
			count, p, ok := readULEB(pos)
			if !ok {
				return nil, os.ErrInvalid
			}
			for i := uint32(0); i < count; i++ {
				nameLen, np, ok := readULEB(p)
				if !ok || np+int(nameLen) > end {
					return nil, os.ErrInvalid
				}
				name := string(raw[np : np+int(nameLen)])
				p = np + int(nameLen)
				if p >= end {
					return nil, os.ErrInvalid
				}
				p++
				_, idxNext, ok := readULEB(p)
				if !ok {
					return nil, os.ErrInvalid
				}
				p = idxNext
				exports[name] = true
			}
			return exports, nil
		}
		pos = end
	}
	return exports, nil
}

func TestManifest(t *testing.T) {
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}

	var manifest struct {
		SchemaVersion int      `json:"schema_version"`
		ID            string   `json:"id"`
		Version       string   `json:"version"`
		Kind          string   `json:"kind"`
		Publisher     string   `json:"publisher"`
		Provides      []string `json:"provides"`
		Compatibility struct {
			HostABI       string `json:"host_abi"`
			HostAPI       string `json:"host_api"`
			CoreSDK       string `json:"core_sdk"`
			UrmailVersion string `json:"urmail_version"`
			TestedUpTo    string `json:"tested_up_to"`
		} `json:"compatibility"`
		Frontend struct {
			Entry       string   `json:"entry"`
			Stylesheets []string `json:"stylesheets"`
			RenderMode  string   `json:"render_mode"`
		} `json:"frontend"`
		I18n struct {
			Textdomain string `json:"textdomain"`
			LocalesDir string `json:"locales_dir"`
		} `json:"i18n"`
		NavPlacement   string            `json:"nav_placement"`
		UISlots        []json.RawMessage `json:"ui_slots"`
		CommandActions []json.RawMessage `json:"command_actions"`
		HomeWidgets    []json.RawMessage `json:"home_widgets"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}

	if manifest.SchemaVersion != 4 {
		t.Errorf("manifest.schema_version = %d, want 4", manifest.SchemaVersion)
	}
	if manifest.ID != "telegram-bot" {
		t.Errorf("manifest.id = %q, want %q", manifest.ID, "telegram-bot")
	}
	if manifest.Version != "3.0.3" {
		t.Errorf("manifest.version = %q, want %q", manifest.Version, "3.0.3")
	}
	if manifest.Kind != "plugin" {
		t.Errorf("manifest.kind = %q, want %q", manifest.Kind, "plugin")
	}
	if manifest.Publisher != "urmail-official" {
		t.Errorf("manifest.publisher = %q, want %q", manifest.Publisher, "urmail-official")
	}
	if manifest.I18n.Textdomain != "plugin:telegram-bot" {
		t.Errorf("manifest.i18n.textdomain = %q, want %q", manifest.I18n.Textdomain, "plugin:telegram-bot")
	}
	if manifest.I18n.LocalesDir != "i18n" {
		t.Errorf("manifest.i18n.locales_dir = %q, want %q", manifest.I18n.LocalesDir, "i18n")
	}
	if manifest.Compatibility.CoreSDK != "^2.0.0" {
		t.Errorf("manifest.compatibility.core_sdk = %q, want %q", manifest.Compatibility.CoreSDK, "^2.0.0")
	}
	if manifest.Compatibility.TestedUpTo != "1.2.0" {
		t.Errorf("manifest.compatibility.tested_up_to = %q, want %q", manifest.Compatibility.TestedUpTo, "1.2.0")
	}
	if manifest.Frontend.Entry != "dist/index.mjs" {
		t.Errorf("manifest.frontend.entry = %q, want %q", manifest.Frontend.Entry, "dist/index.mjs")
	}
	if manifest.Frontend.RenderMode != "esm" {
		t.Errorf("manifest.frontend.render_mode = %q, want %q", manifest.Frontend.RenderMode, "esm")
	}
	if len(manifest.Provides) != 0 {
		t.Errorf("manifest.provides = %v, want empty", manifest.Provides)
	}
	if manifest.NavPlacement != "" || len(manifest.UISlots) != 0 || len(manifest.CommandActions) != 0 || len(manifest.HomeWidgets) != 0 {
		t.Errorf("deprecated v3 fields must be removed in manifest v4")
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
