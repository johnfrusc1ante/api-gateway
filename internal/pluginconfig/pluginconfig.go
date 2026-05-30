package pluginconfig

import "fmt"

func String(cfg map[string]any, key string, defaultValue string) (string, error) {
	if cfg == nil {
		return defaultValue, nil
	}

	value, ok := cfg[key]
	if !ok {
		return defaultValue, nil
	}

	stringValue, ok := value.(string)
	if !ok {
		return "", fmt.Errorf("%s must be string", key)
	}

	return stringValue, nil
}

func Bool(cfg map[string]any, key string, defaultValue bool) (bool, error) {
	if cfg == nil {
		return defaultValue, nil
	}

	value, ok := cfg[key]
	if !ok {
		return defaultValue, nil
	}

	boolValue, ok := value.(bool)
	if !ok {
		return false, fmt.Errorf("%s must be boolean", key)
	}

	return boolValue, nil
}

func Int(cfg map[string]any, key string, defaultValue int) (int, error) {
	if cfg == nil {
		return defaultValue, nil
	}

	value, ok := cfg[key]
	if !ok {
		return defaultValue, nil
	}

	switch typed := value.(type) {
	case int:
		return typed, nil

	case int64:
		return int(typed), nil

	case int32:
		return int(typed), nil

	case float64:
		if typed != float64(int(typed)) {
			return 0, fmt.Errorf("%s must be integer", key)
		}

		return int(typed), nil

	case float32:
		if typed != float32(int(typed)) {
			return 0, fmt.Errorf("%s must be integer", key)
		}

		return int(typed), nil

	default:
		return 0, fmt.Errorf("%s must be integer", key)
	}
}

func StringSlice(cfg map[string]any, key string, defaultValue []string) ([]string, error) {
	if cfg == nil {
		return defaultValue, nil
	}

	value, ok := cfg[key]
	if !ok {
		return defaultValue, nil
	}

	switch typed := value.(type) {
	case []string:
		return typed, nil

	case []any:
		result := make([]string, 0, len(typed))

		for i, item := range typed {
			stringValue, ok := item.(string)
			if !ok {
				return nil, fmt.Errorf("%s[%d] must be string", key, i)
			}

			result = append(result, stringValue)
		}

		return result, nil

	default:
		return nil, fmt.Errorf("%s must be list of strings", key)
	}
}
