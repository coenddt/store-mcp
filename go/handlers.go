package storemcp

import (
	"context"
	"strings"

	gostore "github.com/coenddt/go-store"
)

// CallContext is the per-request trusted identity and MCP metadata.
type CallContext struct {
	Ctx  context.Context
	Actx *gostore.Context
	Meta map[string]any
}

func modelHandler(st Store, name, toolName, projection, idField string) Handler {
	verb := toolName[:len(toolName)-len(name)-1]
	condition := func(id string) map[string]any { return map[string]any{idField: id} }
	return func(call *CallContext, args map[string]any) (any, error) {
		ctx := call.Ctx
		actx := call.Actx
		id := asString(args, "id")
		switch verb {
		case "get":
			doc, err := st.QueryOne(ctx, name+"($condition: @c0)"+projection, map[string]any{"c0": condition(id)}, actx)
			if err != nil {
				return nil, err
			}
			if doc == nil {
				return nil, &SkinError{Code: "not_found", LegacyCode: "notFound", Message: name + " " + id + " not found"}
			}
			return doc, nil
		case "list":
			params, err := asParams(args["params"])
			if err != nil {
				return nil, err
			}
			q := asString(args, "q")
			if q == "" {
				q = projection
			}
			return st.Query(ctx, name+q, params, actx)
		case "create":
			body, err := AssertObject(args["body"], "body")
			if err != nil {
				return nil, err
			}
			return st.Insert(ctx, name, body, actx)
		case "update":
			set, err := AssertObject(args["set"], "set")
			if err != nil {
				return nil, err
			}
			return st.Update(ctx, name, condition(id), set, actx)
		case "delete":
			return st.Remove(ctx, name, condition(id), actx)
		default:
			return nil, &SkinError{Code: "planError", Message: "未知工具动词: " + verb}
		}
	}
}

func globalHandler(st Store, opts Options, name string) Handler {
	switch name {
	case "query":
		return queryHandler(st, opts.Text2Query)
	case "describe_schemas":
		return describeHandler(opts.Describer)
	default:
		return nil
	}
}

func queryHandler(st Store, profile Text2Query) Handler {
	return func(call *CallContext, args map[string]any) (any, error) {
		gql := asString(args, "gql")
		if strings.TrimSpace(gql) == "" {
			return nil, invalidParam("gql 必须为非空字符串（自模型名始，spec/02）")
		}
		params, err := asParams(args["params"])
		if err != nil {
			return nil, err
		}
		var out []map[string]any
		run := func(ctx context.Context) error {
			rows, queryErr := st.Query(ctx, gql, params, call.Actx)
			if queryErr != nil {
				return queryErr
			}
			out = rows
			return nil
		}
		if profile == nil {
			return nil, &SkinError{Code: "planError", Message: "query 工具强制 text2query 档，但 Options.Text2Query 未配置"}
		}
		if err := profile(call.Ctx, run); err != nil {
			return nil, err
		}
		return out, nil
	}
}

func describeHandler(describer Describer) Handler {
	return func(call *CallContext, _ map[string]any) (any, error) {
		if describer == nil {
			return nil, &SkinError{Code: "planError", Message: "store 未提供 DescribeForAI（需注入实现该端口的宿主）"}
		}
		return describer.DescribeForAI(call.Actx)
	}
}

func askHandler(opts Options) Handler {
	return func(call *CallContext, args map[string]any) (any, error) {
		question := asString(args, "question")
		if strings.TrimSpace(question) == "" {
			return nil, invalidParam("question 必须为非空自然语言字符串")
		}
		actx := opts.AskContext
		if requestActx, ok := AskContextFrom(call.Ctx); ok {
			actx = requestActx
		}
		result, err := opts.Asker.Ask(call.Ctx, question, actx)
		if err != nil {
			return nil, err
		}
		return map[string]any{"data": result.Data, "attempts": result.Attempts, "events": result.Events}, nil
	}
}
