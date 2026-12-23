package manifest_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

func TestGlobalConfigChecks(t *testing.T) {
	const entry = `{"key": "server", "json_schema": "{\"type\":\"object\",\"properties\":{\"url\":{\"type\":\"string\"},\"api_key\":{\"type\":\"string\",\"writeOnly\":true}}}"%s}`
	for _, tc := range []struct {
		name, list, declared, metadata, wantErr string
	}{
		{name: "accepted", list: "global_config_schema", declared: `, "check_before_save": true, "destination_fields": ["url"]`, metadata: `{"configuration_check": true}`},
		{name: "destination fields need no check", list: "global_config_schema", declared: `, "destination_fields": ["url"]`, metadata: `{}`},
		{name: "a save check needs the service", list: "global_config_schema", declared: `, "check_before_save": true`, metadata: `{}`, wantErr: "configuration_check"},
		{name: "unknown destination field", list: "global_config_schema", declared: `, "destination_fields": ["host"]`, metadata: `{}`, wantErr: `unknown field "host"`},
		{name: "user configuration", list: "user_config_schema", declared: `, "destination_fields": ["url"]`, metadata: `{}`, wantErr: "only global_config_schema"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := fmt.Sprintf(`{"plugin_id": "silo.example", "version": "1.0.0", "silo_api_version": "v1", "metadata": %s, %q: [%s]}`,
				tc.metadata, tc.list, fmt.Sprintf(entry, tc.declared))
			loaded, err := manifest.Load([]byte(raw))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("Load = %v, want an error with %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := loaded.GetGlobalConfigSchema()[0].GetDestinationFields(); len(got) != 1 || got[0] != "url" {
				t.Fatalf("destination fields = %v", got)
			}
		})
	}
}

func TestRepeatableConfig(t *testing.T) {
	const form = `, "admin_form": {"fields": [{"key": "name", "label": "Name", "control": "ADMIN_FORM_CONTROL_TEXT"%s}]}`
	named := fmt.Sprintf(form, `, "required": true`)
	for name, tc := range map[string]struct{ key, declared, more, list, wantErr string }{
		"accepted":                    {declared: `, "repeatable": true, "name_field": "name"` + named},
		"needs a name field":          {declared: `, "repeatable": true` + named, wantErr: "needs a name_field"},
		"unknown name field":          {declared: `, "repeatable": true, "name_field": "title"` + named, wantErr: "needs a name_field"},
		"optional name field":         {declared: `, "repeatable": true, "name_field": "name"` + fmt.Sprintf(form, ""), wantErr: "must be a required text field"},
		"a name field alone":          {declared: `, "name_field": "name"` + named, wantErr: "without repeatable"},
		"a key with a slash":          {key: "more/servers", declared: `, "repeatable": true, "name_field": "name"` + named, wantErr: "repeatable key"},
		"required":                    {declared: `, "required": true, "repeatable": true, "name_field": "name"` + named, wantErr: "can't be required"},
		"another key that looks like": {declared: `, "repeatable": true, "name_field": "name"` + named, more: `, {"key": "servers/a1", "json_schema": "{}"}`, wantErr: "looks like an entry"},
		"user configuration":          {declared: `, "repeatable": true, "name_field": "name"` + named, list: "user_config_schema", wantErr: "only global_config_schema"},
	} {
		if tc.key == "" {
			tc.key = "servers"
		}
		if tc.list == "" {
			tc.list = "global_config_schema"
		}
		raw := fmt.Sprintf(`{"plugin_id": "silo.example", "version": "1.0.0", "silo_api_version": "v1", %q: [{"key": %q, "json_schema": "{\"type\":\"object\",\"properties\":{\"name\":{\"type\":\"string\"}}}"%s}%s]}`,
			tc.list, tc.key, tc.declared, tc.more)
		_, err := manifest.Load([]byte(raw))
		if tc.wantErr == "" && err != nil || tc.wantErr != "" && (err == nil || !strings.Contains(err.Error(), tc.wantErr)) {
			t.Errorf("%s: Load = %v, want %q", name, err, tc.wantErr)
		}
	}
}
