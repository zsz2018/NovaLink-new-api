package common

import (
	"errors"

	"github.com/QuantumNous/new-api/setting/reasoning"
)

// ResolveChannelModelMapping follows the channel's model redirects to the final name.
func ResolveChannelModelMapping(modelMap map[string]string, name string) (target string, selfMapped bool, err error) {
	if len(modelMap) == 0 {
		return name, false, nil
	}
	current := name
	visited := map[string]bool{name: true}
	for {
		mapped := modelMap[current]
		if mapped == "" {
			base := reasoning.BaseModelName(current)
			if base != current {
				mapped = modelMap[base]
			}
		}
		if mapped == "" || mapped == current {
			return current, mapped != "" && current == name, nil
		}
		if visited[mapped] {
			return "", false, errors.New("model_mapping_contains_cycle")
		}
		visited[mapped] = true
		current = mapped
	}
}
