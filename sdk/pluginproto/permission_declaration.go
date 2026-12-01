package pluginproto

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"slices"
	"strings"
)

// PermissionNode 的叶子用字符串表示，分组用含有 name、children 的对象表示。
type PermissionNode struct {
	Name        string            `json:"name"`
	Description map[string]string `json:"description,omitempty"`
	Children    []PermissionNode  `json:"children,omitempty"`
}

type PermissionRequirement struct {
	Name     string `json:"name"`
	Required bool   `json:"required"`
}

type PermissionDeclaration struct {
	Provides []PermissionNode        `json:"provides"`
	Requires []PermissionRequirement `json:"requires"`
}

func strictDeclarationJSON(data []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("unexpected declaration data")
	}
	return nil
}

func (p PermissionNode) MarshalJSON() ([]byte, error) {
	if len(p.Children) == 0 && len(p.Description) == 0 {
		return json.Marshal(p.Name)
	}
	type node PermissionNode
	return json.Marshal(node(p))
}

func (p *PermissionNode) UnmarshalJSON(data []byte) error {
	return parsePermissionNode(data, p, 0)
}

func parsePermissionNode(data []byte, p *PermissionNode, depth int) error {
	if depth >= 12 {
		return errors.New("permission tree exceeds maximum depth")
	}
	if len(data) > 0 && data[0] == '"' {
		*p = PermissionNode{}
		return json.Unmarshal(data, &p.Name)
	}
	var item struct {
		Name        string            `json:"name"`
		Description map[string]string `json:"description"`
		Children    []json.RawMessage `json:"children"`
	}
	if err := strictDeclarationJSON(data, &item); err != nil {
		return err
	}
	if len(item.Children) > 128 {
		return errors.New("invalid permission group")
	}
	*p = PermissionNode{Name: item.Name, Description: item.Description, Children: make([]PermissionNode, len(item.Children))}
	for i, child := range item.Children {
		if err := parsePermissionNode(child, &p.Children[i], depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (p PermissionRequirement) MarshalJSON() ([]byte, error) {
	if p.Required {
		return json.Marshal(p.Name)
	}
	type requirement PermissionRequirement
	return json.Marshal(requirement(p))
}

func (p *PermissionRequirement) UnmarshalJSON(data []byte) error {
	*p = PermissionRequirement{Required: true}
	if len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, &p.Name)
	}
	var item struct {
		Name     string          `json:"name"`
		Required json.RawMessage `json:"required"`
	}
	if err := strictDeclarationJSON(data, &item); err != nil {
		return err
	}
	p.Name = item.Name
	switch string(item.Required) {
	case "", "true":
		return nil
	case "false":
		p.Required = false
		return nil
	default:
		return errors.New("required must be a boolean")
	}
}

func (p PermissionDeclaration) MarshalJSON() ([]byte, error) {
	if p.Provides == nil {
		p.Provides = []PermissionNode{}
	}
	if p.Requires == nil {
		p.Requires = []PermissionRequirement{}
	}
	type declaration PermissionDeclaration
	return json.Marshal(declaration(p))
}

func cloneNodes(nodes []PermissionNode) []PermissionNode {
	result := slices.Clone(nodes)
	for i := range result {
		result[i].Children = cloneNodes(result[i].Children)
		result[i].Description = maps.Clone(result[i].Description)
	}
	return result
}

func permissionPath(name string, allowSuffix bool) bool {
	if len(name) == 0 || len(name) > 160 {
		return false
	}
	if allowSuffix && strings.HasSuffix(name, "*") {
		name = strings.TrimSuffix(strings.TrimSuffix(name, "*"), ".")
	}
	if name == "" {
		return false
	}
	for _, part := range strings.Split(name, ".") {
		if len(part) == 0 || part[0] < 'a' || part[0] > 'z' {
			return false
		}
		for _, r := range part {
			if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' && r != '_' {
				return false
			}
		}
	}
	return true
}

func (p PermissionDeclaration) Validate() error {
	budget := 128
	var tree func([]PermissionNode, int) bool
	tree = func(nodes []PermissionNode, depth int) bool {
		if depth > 12 {
			return false
		}
		seen := map[string]bool{}
		for _, node := range nodes {
			budget--
			if budget < 0 || strings.Contains(node.Name, ".") || !permissionPath(node.Name, false) || seen[node.Name] || node.Description != nil && !validSettingLabels(node.Description) {
				return false
			}
			seen[node.Name] = true
			if len(node.Children) > 0 && !tree(node.Children, depth+1) {
				return false
			}
		}
		return true
	}
	if !tree(p.Provides, 1) || len(p.Requires) > 128 {
		return Failure("PROTOCOL_MISMATCH", "Invalid provided permissions")
	}
	seen := map[string]bool{}
	for _, req := range p.Requires {
		if !permissionPath(req.Name, true) || seen[req.Name] {
			return Failure("PROTOCOL_MISMATCH", "Invalid or duplicate required permission")
		}
		seen[req.Name] = true
	}
	return nil
}

// Matches 只匹配具体权限。通配符只允许出现在依赖表达式末尾。
func (p PermissionRequirement) Matches(name string) bool {
	if !permissionPath(name, false) || !permissionPath(p.Name, true) {
		return false
	}
	if prefix, ok := strings.CutSuffix(p.Name, "*"); ok {
		return strings.HasPrefix(name, prefix)
	}
	return name == p.Name
}

// Requests 判断清单是否申请了具体权限。配置与私有库读取属于每个实例的基础权限。
func (p PermissionDeclaration) Requests(name string) bool {
	if name == "configuration.read" || name == "database.read" {
		return true
	}
	for _, req := range p.Requires {
		if req.Matches(name) {
			return true
		}
	}
	return false
}
