package service

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/alireza0/s-ui/database/model"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"
)

const (
	clashTemplateKey = "subClashExt"
	clashAllKey      = "subClashSprtAll"
)

var errClashGroupCycle = errors.New("clash_group_cycle")

// Compare the effective pair of settings in the same transaction as the save.
// Turning off 'all' can turn a placeholder into a reference to a named group.
func checkClashGroups(tx *gorm.DB, patch map[string]string) error {
	raw, changed := patch[clashTemplateKey]
	all, toggled := patch[clashAllKey]
	if !changed && !toggled {
		return nil
	}
	var rows []model.Setting
	if err := tx.Where("key IN ?", []string{clashTemplateKey, clashAllKey}).Order("id").Find(&rows).Error; err != nil {
		return err
	}
	current := map[string]string{clashTemplateKey: defaultValueMap[clashTemplateKey], clashAllKey: defaultValueMap[clashAllKey]}
	for _, row := range rows {
		current[row.Key] = row.Value
	}
	if !changed {
		raw = current[clashTemplateKey]
	}
	if !toggled {
		all = current[clashAllKey]
	}
	raw = normalizeSettingValue(raw)
	enabled, _ := strconv.ParseBool(normalizeSettingValue(all))
	previous, _ := strconv.ParseBool(current[clashAllKey])
	if raw == current[clashTemplateKey] && enabled == previous {
		return nil
	}
	return checkNewGroupCycles(current[clashTemplateKey], raw, previous, enabled)
}

type clashGraph map[string]map[string]bool

// Only explicit references to declared groups form edges. Provider IDs, proxy
// names and generated nodes do not. Merge repeated names as the renderer does.
func clashGroupGraph(raw string, all bool) clashGraph {
	var template struct {
		Groups []any `yaml:"proxy-groups"`
	}
	if yaml.Unmarshal([]byte(raw), &template) != nil {
		return nil
	}
	members, exclusions := clashGroupMembers(template.Groups, all)
	edges := clashGraph{}
	for name, list := range members {
		edges[name] = groupTargets(list, members, exclusions[name])
	}
	return edges
}

func clashGroupMembers(groups []any, all bool) (map[string][]string, map[string]string) {
	members := map[string][]string{}
	exclusions := map[string]string{}
	for _, entry := range groups {
		g, _ := entry.(map[string]any)
		name, _ := g["name"].(string)
		if name == "" {
			continue
		}
		list, _ := g["proxies"].([]any)
		members[name] = append(members[name], clashMemberNames(list, all)...)
		if _, ok := exclusions[name]; !ok && g["exclude-filter"] != nil {
			exclusions[name], _ = g["exclude-filter"].(string)
		}
	}
	return members, exclusions
}

func groupTargets(list []string, members map[string][]string, filter string) map[string]bool {
	targets := map[string]bool{}
	for _, target := range list {
		if _, known := members[target]; known {
			targets[target] = true
		}
	}
	if filter == "" || len(targets) == 0 {
		return targets
	}
	// Check only actual group links. Dynamic proxy names cannot close a cycle.
	excluded, err := MatchClashNames(slices.Collect(maps.Keys(targets)), filter)
	if err != nil {
		return nil
	}
	for _, target := range excluded {
		delete(targets, target)
	}
	return targets
}

func clashMemberNames(list []any, all bool) []string {
	var names []string
	for _, item := range list {
		name, _ := item.(string)
		if name != "" && !(all && strings.EqualFold(name, "all")) {
			names = append(names, name)
		}
	}
	return names
}

// A new edge is cyclic exactly when both ends are in the same strongly
// connected component. This also catches new links inside a legacy cycle.
func checkNewGroupCycles(before, after string, oldAll, newAll bool) error {
	graph := clashGroupGraph(after, newAll)
	if len(graph) == 0 {
		return nil
	}
	components := graph.components()
	var old clashGraph
	for name, targets := range graph {
		for target := range targets {
			if components[name] != components[target] {
				continue
			}
			if old == nil {
				old = clashGroupGraph(before, oldAll)
			}
			if !old[name][target] {
				return errClashGroupCycle
			}
		}
	}
	return nil
}

func (graph clashGraph) components() map[string]string {
	reverse := clashGraph{}
	order := make([]string, 0, len(graph))
	var visit func(string)
	visit = func(name string) {
		if reverse[name] != nil {
			return
		}
		reverse[name] = map[string]bool{}
		for target := range graph[name] {
			visit(target)
			reverse[target][name] = true
		}
		order = append(order, name)
	}
	for name := range graph {
		visit(name)
	}
	roots := map[string]string{}
	var mark func(string, string)
	mark = func(name, root string) {
		if roots[name] != "" {
			return
		}
		roots[name] = root
		for parent := range reverse[name] {
			mark(parent, root)
		}
	}
	for i := len(order) - 1; i >= 0; i-- {
		mark(order[i], order[i])
	}
	return roots
}
