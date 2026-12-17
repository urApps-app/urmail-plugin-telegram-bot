package main_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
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
	for _, sym := range []string{"handle_http", "on_event", "on_notify", "on_tick", "on_action", "on_config_changed", "on_activate", "on_deactivate", "on_uninstall"} {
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
		Icon          string   `json:"icon"`
		Kind          string   `json:"kind"`
		Publisher     string   `json:"publisher"`
		Provides      []string `json:"provides"`
		Compatibility struct {
			HostABI       string `json:"host_abi"`
			HostAPI       string `json:"host_api"`
			CoreSDK       string `json:"core_sdk"`
			UrmailVersion string `json:"urmail_version"`
			TestedUpTo    string `json:"tested_up_to"`
			UIContract    int    `json:"ui_contract"`
		} `json:"compatibility"`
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
	var rawTop map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawTop); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}

	if manifest.SchemaVersion != 5 {
		t.Errorf("manifest.schema_version = %d, want 5", manifest.SchemaVersion)
	}
	if manifest.ID != "telegram-bot" {
		t.Errorf("manifest.id = %q, want %q", manifest.ID, "telegram-bot")
	}
	// The version is owned by manifest.json; web/package.json must follow it.
	if manifest.Version != "4.5.0" {
		t.Errorf("manifest.version = %q, want %q", manifest.Version, "4.5.0")
	}
	pkgRaw, err := os.ReadFile(filepath.Join("web", "package.json"))
	if err != nil {
		t.Fatalf("read web/package.json: %v", err)
	}
	var pkg struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(pkgRaw, &pkg); err != nil {
		t.Fatalf("parse web/package.json: %v", err)
	}
	if pkg.Version != manifest.Version {
		t.Errorf("web/package.json version = %q, want manifest version %q", pkg.Version, manifest.Version)
	}
	if manifest.Compatibility.UIContract != 2 {
		t.Errorf("manifest.compatibility.ui_contract = %d, want 2", manifest.Compatibility.UIContract)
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
	if manifest.Compatibility.HostABI != "^3.0.0" {
		t.Errorf("manifest.compatibility.host_abi = %q, want %q", manifest.Compatibility.HostABI, "^3.0.0")
	}
	if manifest.Compatibility.UrmailVersion != ">=2.12.0 <3.0.0" {
		t.Errorf("manifest.compatibility.urmail_version = %q, want %q", manifest.Compatibility.UrmailVersion, ">=2.12.0 <3.0.0")
	}
	if manifest.Compatibility.CoreSDK != "^3.0.0" {
		t.Errorf("manifest.compatibility.core_sdk = %q, want %q", manifest.Compatibility.CoreSDK, "^3.0.0")
	}
	if manifest.Compatibility.TestedUpTo != "2.12.0" {
		t.Errorf("manifest.compatibility.tested_up_to = %q, want %q", manifest.Compatibility.TestedUpTo, "2.12.0")
	}
	if manifest.Icon != "assets/icon.svg" {
		t.Errorf("manifest.icon = %q, want %q", manifest.Icon, "assets/icon.svg")
	}
	if iconRaw, err := os.ReadFile(manifest.Icon); err != nil || !strings.Contains(string(iconRaw), "<svg") {
		t.Errorf("manifest.icon %q must exist and contain an SVG element (err=%v)", manifest.Icon, err)
	}
	if len(manifest.Provides) != 1 || manifest.Provides[0] != "approval.channel@1" {
		t.Errorf("manifest.provides = %v, want the approval channel", manifest.Provides)
	}
	if manifest.NavPlacement != "" || len(manifest.UISlots) != 0 || len(manifest.CommandActions) != 0 || len(manifest.HomeWidgets) != 0 {
		t.Errorf("deprecated v3 fields must be removed in manifest v5")
	}
	for _, key := range []string{"hooks", "backend_hooks", "frontend", "events"} {
		if _, ok := rawTop[key]; ok {
			var v []json.RawMessage
			if json.Unmarshal(rawTop[key], &v) == nil && len(v) == 0 {
				t.Errorf("manifest must not carry an empty %q array", key)
			}
		}
	}
}

// Routes are plugin-relative (external URL = /_plugin/<id> + path), public only,
// and must be exactly the paths the WASM entry serves publicly.
func TestManifestRoutes(t *testing.T) {
	raw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var manifest struct {
		Routes []struct {
			Path                 string   `json:"path"`
			PathPrefix           string   `json:"path_prefix"`
			Kind                 string   `json:"kind"`
			Auth                 string   `json:"auth"`
			AllowedScriptOrigins []string `json:"allowed_script_origins"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}
	want := map[string]string{"/webhook": "http", "/app": "sandbox", "/app/api": "http"}
	pathRe := regexp.MustCompile(`^/[A-Za-z0-9._~/-]*$`)
	got := map[string]string{}
	for _, r := range manifest.Routes {
		if r.PathPrefix != "" {
			t.Errorf("route %q: legacy path_prefix must not be used", r.Path)
		}
		if !pathRe.MatchString(r.Path) || strings.Contains(r.Path, "..") || strings.Contains(r.Path, "//") {
			t.Errorf("route path %q is not a valid plugin-relative path", r.Path)
		}
		for _, legacy := range []string{"/tg-app", "/hooks/"} {
			if strings.HasPrefix(r.Path, legacy) {
				t.Errorf("route path %q still uses legacy prefix %q", r.Path, legacy)
			}
		}
		if r.Auth != "public" {
			t.Errorf("route %q auth = %q, want public (plugin_session was removed)", r.Path, r.Auth)
		}
		if len(r.AllowedScriptOrigins) > 5 {
			t.Errorf("route %q declares more than 5 allowed_script_origins", r.Path)
		}
		if r.Kind != "sandbox" && len(r.AllowedScriptOrigins) > 0 {
			t.Errorf("route %q: allowed_script_origins only applies to sandbox routes", r.Path)
		}
		for _, o := range r.AllowedScriptOrigins {
			if !strings.HasPrefix(o, "https://") || strings.ContainsAny(o[len("https://"):], "/*?#") {
				t.Errorf("route %q: allowed_script_origins entry %q must be a bare https origin", r.Path, o)
			}
		}
		got[r.Path] = r.Kind
	}
	for p, kind := range want {
		if got[p] != kind {
			t.Errorf("route %q kind = %q, want %q", p, got[p], kind)
		}
	}
	if len(got) != len(want) {
		t.Errorf("routes = %v, want exactly %v", got, want)
	}
	// The isolated Mini App has no external script dependency.
	for _, r := range manifest.Routes {
		if r.Path == "/app" && len(r.AllowedScriptOrigins) != 0 {
			t.Errorf("/app allowed_script_origins = %v, want empty", r.AllowedScriptOrigins)
		}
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
		"plugin.telegram-bot.name",
		"plugin.telegram-bot.description",
		"plugin.telegram-bot.readme",
		"plugin.telegram.action.test",
		"plugin.telegram.action.test.failed",
		"plugin.telegram.action.test.missing_token",
		"plugin.telegram.action.test.ok",
		"plugin.telegram.action.test.webhook_failed",
		"plugin.telegram.ui.pref_sync_alerts",
		"state.loading",
		"tg_app.bind_additional_title",
		"tg_app.bind_token_title",
		"tg_app.bind_token_desc",
		"tg_app.bind_token_label",
		"tg_app.bind_token_placeholder",
		"tg_app.bind_token_security_note",
		"tg_app.policy_restricted_title",
		"tg_app.policy_restricted_desc",
	}
	for _, k := range requiredKeys {
		if enMap[k] == "" {
			t.Errorf("%s: missing required key %q", enPath, k)
		}
		if zhMap[k] == "" {
			t.Errorf("%s: missing required key %q", zhPath, k)
		}
	}

	// Verify all manifest config_schema and user_settings_schema i18n keys exist in both locales,
	// and ensure removed actions (generate_link_code, duplicate root config_schema.x-actions) stay absent.
	manifestRaw, err := os.ReadFile("manifest.json")
	if err != nil {
		t.Fatalf("read manifest.json: %v", err)
	}
	var manifestDoc map[string]any
	if err := json.Unmarshal(manifestRaw, &manifestDoc); err != nil {
		t.Fatalf("parse manifest.json: %v", err)
	}
	if cfgSchema, ok := manifestDoc["config_schema"].(map[string]any); ok {
		if _, hasRootActions := cfgSchema["x-actions"]; hasRootActions {
			t.Errorf("manifest.json: config_schema must not declare duplicate root x-actions")
		}
	}
	var collectSchemaKeys func(node any, path string)
	collectSchemaKeys = func(node any, path string) {
		switch v := node.(type) {
		case map[string]any:
			for _, field := range []string{"title_key", "description_key", "label_key"} {
				if keyStr, ok := v[field].(string); ok && keyStr != "" {
					if enMap[keyStr] == "" {
						t.Errorf("%s: missing key %q referenced by %s.%s", enPath, keyStr, path, field)
					}
					if zhMap[keyStr] == "" {
						t.Errorf("%s: missing key %q referenced by %s.%s", zhPath, keyStr, path, field)
					}
				}
			}
			if enumKeys, ok := v["x-enum-label-keys"].(map[string]any); ok {
				for opt, rawKey := range enumKeys {
					keyStr, _ := rawKey.(string)
					if keyStr == "" || enMap[keyStr] == "" || zhMap[keyStr] == "" {
						t.Errorf("missing enum label key %q for %s option %q", keyStr, path, opt)
					}
				}
				if enums, ok := v["enum"].([]any); ok {
					for _, e := range enums {
						es, _ := e.(string)
						if _, ok := enumKeys[es]; !ok {
							t.Errorf("%s: enum value %q missing from x-enum-label-keys", path, es)
						}
					}
				}
			}
			if idStr, ok := v["id"].(string); ok && idStr == "generate_link_code" {
				t.Errorf("manifest.json: dead action generate_link_code must remain removed")
			}
			for k, child := range v {
				collectSchemaKeys(child, path+"."+k)
			}
		case []any:
			for _, child := range v {
				collectSchemaKeys(child, path+"[]")
			}
		}
	}
	collectSchemaKeys(manifestDoc["config_schema"], "config_schema")
	collectSchemaKeys(manifestDoc["user_settings_schema"], "user_settings_schema")
	collectSchemaKeys(manifestDoc["actions"], "actions")

	for _, deadPrefix := range []string{"plugin.telegram-bot.widget.", "plugin.telegram.slot.", "plugin.telegram_bot.slot.", "plugin.telegram-bot.command."} {
		for k := range enMap {
			if strings.HasPrefix(k, deadPrefix) {
				t.Errorf("%s: dead key %q should be removed", enPath, k)
			}
		}
	}
}
