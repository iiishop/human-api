package main

import (
	"context"
	"encoding/base64"
	"net/url"

	"github.com/iiishop/human-api/internal/core"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type toolInput struct {
	core.Create
	Attachments []struct {
		Name string `json:"name"`
		Data string `json:"data"`
	} `json:"attachments,omitempty"`
	Async bool `json:"async,omitempty" jsonschema:"Return immediately with a request ID instead of waiting for the human"`
}

type lookup struct {
	ID string `json:"id"`
}

func mcpServe(ctx context.Context, c client) error {
	s := mcp.NewServer(&mcp.Implementation{Name: "human", Version: "1.0.0"}, nil)
	for kind, desc := range map[string]string{
		"ask":     "Ask a human a question and wait for text.",
		"input":   "Request text or file input from a human.",
		"confirm": "Ask a human to approve or reject an operation.",
		"choose":  "Ask a human to select one or more options. Indices start at 1.",
		"review":  "Request a review of attachments. Supply name and base64 data per file.",
	} {
		mcp.AddTool(s, &mcp.Tool{Name: "human_" + kind, Description: desc}, func(ctx context.Context, _ *mcp.CallToolRequest, in toolInput) (*mcp.CallToolResult, core.HumanRequest, error) {
			in.Kind = kind
			for _, f := range in.Attachments {
				data, e := base64.StdEncoding.DecodeString(f.Data)
				if e != nil {
					return nil, core.HumanRequest{}, core.Invalid
				}
				in.Create.Attachments = append(in.Create.Attachments, core.Attachment{Name: f.Name, Data: data})
			}
			if in.SourceApp == "" {
				in.SourceApp = "mcp"
			}
			r, e := c.submit(ctx, in.Create, in.Async)
			return nil, r, e
		})
	}
	mcp.AddTool(s, &mcp.Tool{Name: "human_get_status", Description: "Read a human request by ID or short code."}, func(ctx context.Context, _ *mcp.CallToolRequest, in lookup) (*mcp.CallToolResult, core.HumanRequest, error) {
		var r core.HumanRequest
		e := c.request(ctx, "GET", "/"+url.PathEscape(in.ID), nil, &r)
		return nil, r, e
	})
	return s.Run(ctx, &mcp.StdioTransport{})
}
