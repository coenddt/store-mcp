package storemcp

import (
	"fmt"
	"sort"
	"strings"

	gostore "github.com/coenddt/go-store"
)

// FilterArchived removes XxxDeleted only when Xxx exists in the same registry.
func FilterArchived(names []string) []string {
	set := make(map[string]struct{}, len(names))
	for _, name := range names {
		set[name] = struct{}{}
	}
	out := make([]string, 0, len(names))
	for _, name := range names {
		if strings.HasSuffix(name, "Deleted") {
			if _, ok := set[strings.TrimSuffix(name, "Deleted")]; ok {
				continue
			}
		}
		out = append(out, name)
	}
	return out
}

// SchemaProjection returns fields followed by computes, sorted within each
// section for deterministic Go map iteration.
func SchemaProjection(defn map[string]any) string {
	keys := make([]string, 0)
	seen := map[string]struct{}{}
	for _, section := range []string{"fields", "computes"} {
		object, _ := defn[section].(map[string]any)
		sectionKeys := make([]string, 0, len(object))
		for key := range object {
			sectionKeys = append(sectionKeys, key)
		}
		sort.Strings(sectionKeys)
		for _, key := range sectionKeys {
			if _, exists := seen[key]; exists {
				continue
			}
			seen[key] = struct{}{}
			keys = append(keys, key)
		}
	}
	if len(keys) == 0 {
		return ""
	}
	return " { " + strings.Join(keys, ", ") + " }"
}

func idFieldOf(defn map[string]any) string {
	if value, _ := defn["idField"].(string); value != "" {
		return value
	}
	return "_id"
}

func objectSchema(properties map[string]any, required []string) map[string]any {
	if required == nil {
		required = []string{}
	}
	return map[string]any{"type": "object", "properties": properties, "required": required}
}

func stringProperty(description string) map[string]any {
	return map[string]any{"type": "string", "description": description}
}

func objectProperty(description string) map[string]any {
	return map[string]any{"type": "object", "description": description}
}

func modelTools(name, description string) []Tool {
	desc := description
	if desc == "" {
		desc = fmt.Sprintf("%s（MCP 工具面，由 schema 自动生成）", name)
	}
	d := func(action string) string { return desc + " — " + action }
	return []Tool{
		{Name: "get_" + name, Description: d("按 id 查单条"), InputSchema: objectSchema(map[string]any{"id": stringProperty("文档 id（原样透传）")}, []string{"id"})},
		{Name: "list_" + name, Description: d("列表查询：q 为自模型名始的 GQL 余部（与 REST ?q= 同源），空则按 schema 投影"), InputSchema: objectSchema(map[string]any{
			"q":      stringProperty(`GQL 余部，如 "($condition: @c0) -> { name }"`),
			"params": objectProperty("GQL params（键 = 去掉 @ 的引用名）"),
		}, []string{})},
		{Name: "create_" + name, Description: d("插入文档"), InputSchema: objectSchema(map[string]any{"body": objectProperty("文档对象")}, []string{"body"})},
		{Name: "update_" + name, Description: d("按 id 定位后部分更新"), InputSchema: objectSchema(map[string]any{"id": stringProperty(""), "set": objectProperty("待更新字段集")}, []string{"id", "set"})},
		{Name: "delete_" + name, Description: d("按 id 定位删除"), InputSchema: objectSchema(map[string]any{"id": stringProperty("")}, []string{"id"})},
	}
}

func globalTools() []Tool {
	return []Tool{
		{Name: "query", Description: "全局 GQL 直查（只读沙箱：强制 text2query 档，core 硬限 1000 行 / 深度 3，禁 route_override）。gql 为自模型名始的完整 GQL 查询串，条件值一律参数化（@key 引用，值放 params）", InputSchema: objectSchema(map[string]any{"gql": map[string]any{"type": "string"}, "params": map[string]any{"type": "object"}}, []string{"gql"})},
		{Name: "describe_schemas", Description: "列出可用数据模型及其字段/关系/计算列（权限过滤后的紧凑 JSON）。翻译 GQL 前先调用本工具获取 schema；无权限上下文时仅返回模型名与字段名", InputSchema: objectSchema(map[string]any{}, []string{})},
	}
}

func askTool() Tool {
	return Tool{Name: "ask", Description: "AI 问数（只读）：自然语言 → 宿主 ask() 编排（LLM 翻译 → text2query 档校验执行 → 失败结构化回喂重试）。成功返回 {data, attempts, events}；失败显式报错（不降级、不返回空结果）", InputSchema: objectSchema(map[string]any{"question": stringProperty("自然语言问题")}, []string{"question"})}
}

// Surface is the generated tool catalog and executable handler table.
type Surface struct {
	Tools    []Tool
	Handlers map[string]Handler
}

// Handler executes one tool with trusted request identity.
type Handler func(ctx *CallContext, args map[string]any) (any, error)

// BuildSurface resolves schemas, annotations and optional ask registration.
func BuildSurface(st Store, opts Options) (*Surface, error) {
	opts = opts.withDefaults()
	if opts.Describer == nil {
		switch typed := st.(type) {
		case Describer:
			opts.Describer = typed
		case *gostore.Store:
			opts.Describer = GoStoreDescriber{Store: typed}
		}
	}
	names := opts.Resources
	if names == nil {
		list, err := st.ListSchemas()
		if err != nil {
			return nil, err
		}
		names = FilterArchived(list)
	}
	surface := &Surface{Handlers: map[string]Handler{}}
	add := func(tool Tool, handler Handler) error {
		for _, existing := range surface.Tools {
			if existing.Name == tool.Name {
				return fmt.Errorf("ERR_NAME_CONFLICT:工具名 %q 冲突（spec/01）", tool.Name)
			}
		}
		surface.Tools = append(surface.Tools, tool)
		surface.Handlers[tool.Name] = handler
		return nil
	}
	for _, name := range names {
		defn, err := st.SchemaDefinition(name)
		if err != nil {
			return nil, err
		}
		if hidden, _ := definitionFlag(defn, "x-mcp", "hidden"); hidden {
			continue
		}
		projection := SchemaProjection(defn)
		idField := idFieldOf(defn)
		for _, tool := range modelTools(name, descriptionOf(defn)) {
			if err := add(tool, modelHandler(st, name, tool.Name, projection, idField)); err != nil {
				return nil, err
			}
		}
	}
	for _, tool := range globalTools() {
		if err := add(tool, globalHandler(st, opts, tool.Name)); err != nil {
			return nil, err
		}
	}
	if opts.EnableAsk {
		if opts.Asker == nil || opts.AskContext == nil {
			return nil, fmt.Errorf("store-mcp: ask 已启用，但 Asker 与 AskContext 必须同时配置（fail-secure）")
		}
		if err := add(askTool(), askHandler(opts)); err != nil {
			return nil, err
		}
	}
	return surface, nil
}

func definitionFlag(defn map[string]any, section, key string) (bool, error) {
	object, _ := defn[section].(map[string]any)
	value, _ := object[key].(bool)
	return value, nil
}

func descriptionOf(defn map[string]any) string {
	value, _ := defn["description"].(string)
	return value
}

// ExportTools returns only the MCP tool descriptors.
func ExportTools(st Store, opts Options) ([]Tool, error) {
	surface, err := BuildSurface(st, opts)
	if err != nil {
		return nil, err
	}
	return surface.Tools, nil
}
