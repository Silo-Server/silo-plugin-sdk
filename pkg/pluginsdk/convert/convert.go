package convert

import (
	"encoding/json"
	"fmt"

	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/types/known/structpb"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
)

// capabilityUnmarshal decodes stored capability metadata tolerantly. Unknown
// fields and enum names are dropped rather than rejected, so a node on an older
// SDK, in a mixed-version cluster sharing one database, can still load
// descriptors written by a newer one.
var capabilityUnmarshal = protojson.UnmarshalOptions{DiscardUnknown: true}

type CapabilityRecord struct {
	Type     string
	ID       string
	Metadata map[string]any
}

func CapabilityRecordsFromManifest(manifest *pluginv1.PluginManifest) ([]CapabilityRecord, error) {
	records := make([]CapabilityRecord, 0, len(manifest.GetCapabilities()))
	for _, descriptor := range manifest.GetCapabilities() {
		metadata, err := capabilityMetadata(descriptor)
		if err != nil {
			return nil, err
		}
		records = append(records, CapabilityRecord{
			Type:     descriptor.GetType(),
			ID:       descriptor.GetId(),
			Metadata: metadata,
		})
	}
	return records, nil
}

func DecodeCapability(record CapabilityRecord) (*pluginv1.CapabilityDescriptor, error) {
	descriptor := &pluginv1.CapabilityDescriptor{
		Type: record.Type,
		Id:   record.ID,
	}
	if record.Metadata == nil {
		return descriptor, nil
	}

	if displayName, ok := record.Metadata["display_name"].(string); ok {
		descriptor.DisplayName = displayName
	}
	if description, ok := record.Metadata["description"].(string); ok {
		descriptor.Description = description
	}
	if subscriptions, ok := record.Metadata["subscriptions"]; ok {
		list, err := toStringSlice(subscriptions)
		if err != nil {
			return nil, err
		}
		descriptor.Subscriptions = list
	}
	if authModes, ok := record.Metadata["auth_modes"]; ok {
		list, err := toStringSlice(authModes)
		if err != nil {
			return nil, err
		}
		descriptor.AuthModes = list
	}
	if iconURL, ok := record.Metadata["icon_url"].(string); ok {
		descriptor.IconUrl = iconURL
	}
	if watchSync, ok := record.Metadata["watch_sync_provider"]; ok {
		data, err := json.Marshal(watchSync)
		if err != nil {
			return nil, fmt.Errorf("encode watch sync provider descriptor: %w", err)
		}
		var typed pluginv1.WatchSyncProviderDescriptor
		if err := capabilityUnmarshal.Unmarshal(data, &typed); err != nil {
			return nil, fmt.Errorf("decode watch sync provider descriptor: %w", err)
		}
		descriptor.WatchSyncProvider = &typed
	}
	if requestRouter, ok := record.Metadata["request_router"]; ok {
		data, err := json.Marshal(requestRouter)
		if err != nil {
			return nil, fmt.Errorf("encode request router descriptor: %w", err)
		}
		var typed pluginv1.RequestRouterDescriptor
		if err := capabilityUnmarshal.Unmarshal(data, &typed); err != nil {
			return nil, fmt.Errorf("decode request router descriptor: %w", err)
		}
		descriptor.RequestRouter = &typed
	}
	if channel, ok := record.Metadata["notification_channel"]; ok {
		data, err := json.Marshal(channel)
		if err != nil {
			return nil, fmt.Errorf("encode notification channel descriptor: %w", err)
		}
		var typed pluginv1.NotificationChannelDescriptor
		if err := capabilityUnmarshal.Unmarshal(data, &typed); err != nil {
			return nil, fmt.Errorf("decode notification channel descriptor: %w", err)
		}
		descriptor.NotificationChannel = &typed
	}
	if tracker, ok := record.Metadata["issue_tracker"]; ok {
		data, err := json.Marshal(tracker)
		if err != nil {
			return nil, fmt.Errorf("encode issue tracker descriptor: %w", err)
		}
		var typed pluginv1.IssueTrackerDescriptor
		if err := capabilityUnmarshal.Unmarshal(data, &typed); err != nil {
			return nil, fmt.Errorf("decode issue tracker descriptor: %w", err)
		}
		descriptor.IssueTracker = &typed
	}
	if system, ok := record.Metadata["request_system"]; ok {
		data, err := json.Marshal(system)
		if err != nil {
			return nil, fmt.Errorf("encode request system descriptor: %w", err)
		}
		var typed pluginv1.RequestSystemDescriptor
		if err := capabilityUnmarshal.Unmarshal(data, &typed); err != nil {
			return nil, fmt.Errorf("decode request system descriptor: %w", err)
		}
		descriptor.RequestSystem = &typed
	}
	if task, ok := record.Metadata["scheduled_task"]; ok {
		data, err := json.Marshal(task)
		if err != nil {
			return nil, fmt.Errorf("encode scheduled task descriptor: %w", err)
		}
		var typed pluginv1.ScheduledTaskDescriptor
		if err := capabilityUnmarshal.Unmarshal(data, &typed); err != nil {
			return nil, fmt.Errorf("decode scheduled task descriptor: %w", err)
		}
		descriptor.ScheduledTask = &typed
	}
	if configSchema, ok := record.Metadata["config_schema"]; ok {
		schemas, err := decodeConfigSchemas(configSchema)
		if err != nil {
			return nil, err
		}
		descriptor.ConfigSchema = schemas
	}
	if metadataValue, ok := record.Metadata["metadata"]; ok {
		structValue, err := structpb.NewStruct(toStringAnyMap(metadataValue))
		if err != nil {
			return nil, fmt.Errorf("decode capability metadata struct: %w", err)
		}
		descriptor.Metadata = structValue
	}

	return descriptor, nil
}

func capabilityMetadata(descriptor *pluginv1.CapabilityDescriptor) (map[string]any, error) {
	if descriptor == nil {
		return nil, fmt.Errorf("capability descriptor is required")
	}

	metadata := map[string]any{
		"display_name": descriptor.GetDisplayName(),
		"description":  descriptor.GetDescription(),
	}
	if len(descriptor.GetSubscriptions()) > 0 {
		metadata["subscriptions"] = append([]string(nil), descriptor.GetSubscriptions()...)
	}
	if len(descriptor.GetAuthModes()) > 0 {
		metadata["auth_modes"] = append([]string(nil), descriptor.GetAuthModes()...)
	}
	if descriptor.GetIconUrl() != "" {
		metadata["icon_url"] = descriptor.GetIconUrl()
	}
	if descriptor.GetWatchSyncProvider() != nil {
		data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(descriptor.GetWatchSyncProvider())
		if err != nil {
			return nil, fmt.Errorf("encode watch sync provider descriptor: %w", err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("decode watch sync provider descriptor JSON: %w", err)
		}
		metadata["watch_sync_provider"] = value
	}
	if descriptor.GetRequestRouter() != nil {
		data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(descriptor.GetRequestRouter())
		if err != nil {
			return nil, fmt.Errorf("encode request router descriptor: %w", err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("decode request router descriptor JSON: %w", err)
		}
		metadata["request_router"] = value
	}
	if descriptor.GetNotificationChannel() != nil {
		data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(descriptor.GetNotificationChannel())
		if err != nil {
			return nil, fmt.Errorf("encode notification channel descriptor: %w", err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("decode notification channel descriptor JSON: %w", err)
		}
		metadata["notification_channel"] = value
	}
	if descriptor.GetIssueTracker() != nil {
		data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(descriptor.GetIssueTracker())
		if err != nil {
			return nil, fmt.Errorf("encode issue tracker descriptor: %w", err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("decode issue tracker descriptor JSON: %w", err)
		}
		metadata["issue_tracker"] = value
	}
	if descriptor.GetRequestSystem() != nil {
		data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(descriptor.GetRequestSystem())
		if err != nil {
			return nil, fmt.Errorf("encode request system descriptor: %w", err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("decode request system descriptor JSON: %w", err)
		}
		metadata["request_system"] = value
	}
	if descriptor.GetScheduledTask() != nil {
		data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(descriptor.GetScheduledTask())
		if err != nil {
			return nil, fmt.Errorf("encode scheduled task descriptor: %w", err)
		}
		var value map[string]any
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("decode scheduled task descriptor JSON: %w", err)
		}
		metadata["scheduled_task"] = value
	}
	if len(descriptor.GetConfigSchema()) > 0 {
		schemas := make([]map[string]any, 0, len(descriptor.GetConfigSchema()))
		for _, schema := range descriptor.GetConfigSchema() {
			if schema == nil {
				schemas = append(schemas, map[string]any{})
				continue
			}
			data, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(schema)
			if err != nil {
				return nil, fmt.Errorf("encode capability config schema: %w", err)
			}
			var value map[string]any
			if err := json.Unmarshal(data, &value); err != nil {
				return nil, fmt.Errorf("decode capability config schema JSON: %w", err)
			}
			// CapabilityRecord.Metadata is a public compatibility boundary. The
			// original scalar-only encoding always emitted these keys, including
			// required=false; protojson omits default-valued fields unless they are
			// restored explicitly.
			value["key"] = schema.GetKey()
			value["title"] = schema.GetTitle()
			value["description"] = schema.GetDescription()
			value["json_schema"] = schema.GetJsonSchema()
			value["required"] = schema.GetRequired()
			schemas = append(schemas, value)
		}
		metadata["config_schema"] = schemas
	}
	if descriptor.GetMetadata() != nil {
		metadata["metadata"] = descriptor.GetMetadata().AsMap()
	}
	return metadata, nil
}

func decodeConfigSchemas(value any) ([]*pluginv1.ConfigSchema, error) {
	entries, ok := value.([]any)
	if !ok {
		if typedEntries, ok := value.([]map[string]any); ok {
			entries = make([]any, 0, len(typedEntries))
			for _, entry := range typedEntries {
				entries = append(entries, entry)
			}
		} else {
			return nil, fmt.Errorf("config_schema must be a list")
		}
	}

	schemas := make([]*pluginv1.ConfigSchema, 0, len(entries))
	for _, entry := range entries {
		rawSchema := toStringAnyMap(entry)
		jsonData, err := json.Marshal(rawSchema)
		if err != nil {
			return nil, fmt.Errorf("encode capability config schema: %w", err)
		}
		var schema pluginv1.ConfigSchema
		if err := capabilityUnmarshal.Unmarshal(jsonData, &schema); err != nil {
			return nil, fmt.Errorf("decode capability config schema: %w", err)
		}
		schemas = append(schemas, &schema)
	}

	return schemas, nil
}

func toStringSlice(value any) ([]string, error) {
	switch typed := value.(type) {
	case []string:
		return append([]string(nil), typed...), nil
	case []any:
		result := make([]string, 0, len(typed))
		for _, entry := range typed {
			text, ok := entry.(string)
			if !ok {
				return nil, fmt.Errorf("subscription value must be a string")
			}
			result = append(result, text)
		}
		return result, nil
	default:
		return nil, fmt.Errorf("subscriptions must be a list")
	}
}

func toStringAnyMap(value any) map[string]any {
	switch typed := value.(type) {
	case map[string]any:
		return typed
	case nil:
		return map[string]any{}
	default:
		return map[string]any{}
	}
}
