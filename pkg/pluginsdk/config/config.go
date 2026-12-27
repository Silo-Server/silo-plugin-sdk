package config

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

var entryID = regexp.MustCompile(`^[a-z0-9]{1,32}$`)

func ValidateManifestGlobalValue(manifest *pluginv1.PluginManifest, key string, value map[string]any) error {
	if manifest == nil {
		return fmt.Errorf("plugin manifest is required")
	}
	return ValidateValue(FindSchema(manifest.GetGlobalConfigSchema(), key), "plugin global config", key, value)
}

func ValidateManifestUserValue(manifest *pluginv1.PluginManifest, key string, value map[string]any) error {
	if manifest == nil {
		return fmt.Errorf("plugin manifest is required")
	}
	return ValidateValue(FindSchema(manifest.GetUserConfigSchema(), key), "plugin user config", key, value)
}

// EntryKey is the key of one entry of a repeatable schema.
func EntryKey(schemaKey, id string) string { return schemaKey + "/" + id }

// SplitEntryKey splits the key of an entry of a repeatable schema into the
// schema's key and the entry's ID. ok is false for any other key.
func SplitEntryKey(key string) (schemaKey, id string, ok bool) {
	schemaKey, id, ok = strings.Cut(key, "/")
	if !ok || schemaKey == "" || !entryID.MatchString(id) {
		return "", "", false
	}
	return schemaKey, id, true
}

// FindSchema returns the schema a configuration key belongs to, or nil. The
// entries of a repeatable schema have keys of their own; the schema's key
// itself has no entry.
func FindSchema(schemas []*pluginv1.ConfigSchema, key string) *pluginv1.ConfigSchema {
	schemaKey, _, isEntry := SplitEntryKey(key)
	for _, schema := range schemas {
		if schema == nil {
			continue
		}
		if schema.GetRepeatable() && isEntry && schema.GetKey() == schemaKey ||
			!schema.GetRepeatable() && schema.GetKey() == key {
			return schema
		}
	}
	return nil
}

func ValidateValue(schema *pluginv1.ConfigSchema, kind string, key string, value map[string]any) error {
	if schema == nil {
		return fmt.Errorf("%s key %q is not declared in the manifest schema", kind, key)
	}

	schemaJSON := strings.TrimSpace(schema.GetJsonSchema())
	if schemaJSON == "" {
		schemaJSON = `{}`
	}

	compiled, err := CompileSchema(schemaJSON)
	if err != nil {
		return fmt.Errorf("compile %s schema %q: %w", kind, key, err)
	}

	configValue := value
	if configValue == nil {
		configValue = map[string]any{}
	}
	if err := compiled.Validate(configValue); err != nil {
		return fmt.Errorf("validate %s %q: %w", kind, key, err)
	}

	return nil
}

// CompileSchema compiles a JSON Schema the way ValidateValue does: draft
// 2020-12 unless the schema names another with $schema, and Go regexp
// (RE2) syntax for pattern. Manifest validation uses it to refuse a schema
// a host could never check values against.
func CompileSchema(schemaJSON string) (*jsonschema.Schema, error) {
	var schemaDoc any
	if err := json.Unmarshal([]byte(schemaJSON), &schemaDoc); err != nil {
		return nil, fmt.Errorf("parse schema: %w", err)
	}
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	const resourceName = "memory://config/schema.json"
	if err := compiler.AddResource(resourceName, schemaDoc); err != nil {
		return nil, fmt.Errorf("load schema: %w", err)
	}
	return compiler.Compile(resourceName)
}
