package demotools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/resonaaaaa/AgentScope/agentscope"
)

type demoProduct struct {
	id                string
	name              string
	price             string
	currency          string
	availableQuantity int
}

type productCatalog map[string]demoProduct

type Tool struct {
	Definition agentscope.ToolDefinition
	Executor   agentscope.ToolExecutor
}

// ProductTools returns fresh definitions and executors for the demo catalog.
func ProductTools() []Tool {
	products := productCatalog{
		"P1001": {
			id: "P1001", name: "Mechanical Keyboard",
			price: "79.99", currency: "USD", availableQuantity: 42,
		},
		"P1002": {
			id: "P1002", name: "Wireless Mouse",
			price: "29.99", currency: "USD", availableQuantity: 15,
		},
	}
	parameters := json.RawMessage(`{
		"type": "object",
		"properties": {
			"product_id": {"type": "string", "description": "Product ID, such as P1001"}
		},
		"required": ["product_id"],
		"additionalProperties": false
	}`)
	return []Tool{
		{
			Definition: agentscope.ToolDefinition{
				Name:        "get_product_info",
				Description: "Get a product's name, price, and currency by product ID.",
				Parameters:  parameters,
			},
			Executor: productInfoTool{products: products},
		},
		{
			Definition: agentscope.ToolDefinition{
				Name:        "get_inventory",
				Description: "Get a product's available inventory by product ID.",
				Parameters:  parameters,
			},
			Executor: inventoryTool{products: products},
		},
	}
}

type productInfoTool struct {
	products productCatalog
}

func (t productInfoTool) Execute(ctx context.Context, c agentscope.ToolCallRequest) (agentscope.ToolResult, error) {
	out, err := t.lookup(ctx, c.Arguments)
	return agentscope.ToolResult{Output: out}, err
}
func (t productInfoTool) lookup(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
	product, err := findProduct(ctx, arguments, t.products)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		ProductID string `json:"product_id"`
		Name      string `json:"name"`
		Price     string `json:"price"`
		Currency  string `json:"currency"`
	}{
		ProductID: product.id,
		Name:      product.name,
		Price:     product.price,
		Currency:  product.currency,
	})
}

type inventoryTool struct {
	products productCatalog
}

func (t inventoryTool) Execute(ctx context.Context, c agentscope.ToolCallRequest) (agentscope.ToolResult, error) {
	out, err := t.lookup(ctx, c.Arguments)
	return agentscope.ToolResult{Output: out}, err
}
func (t inventoryTool) lookup(ctx context.Context, arguments json.RawMessage) (json.RawMessage, error) {
	product, err := findProduct(ctx, arguments, t.products)
	if err != nil {
		return nil, err
	}
	return json.Marshal(struct {
		ProductID         string `json:"product_id"`
		AvailableQuantity int    `json:"available_quantity"`
	}{
		ProductID:         product.id,
		AvailableQuantity: product.availableQuantity,
	})
}

func findProduct(ctx context.Context, arguments json.RawMessage, products productCatalog) (demoProduct, error) {
	if ctx == nil {
		return demoProduct{}, errors.New("tool context is nil")
	}
	if err := ctx.Err(); err != nil {
		return demoProduct{}, err
	}
	var input struct {
		ProductID string `json:"product_id"`
	}
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&input); err != nil {
		return demoProduct{}, fmt.Errorf("invalid product arguments: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return demoProduct{}, errors.New("invalid product arguments: expected one JSON object")
	}
	if input.ProductID == "" || strings.TrimSpace(input.ProductID) != input.ProductID {
		return demoProduct{}, errors.New("invalid product_id")
	}
	product, ok := products[input.ProductID]
	if !ok {
		return demoProduct{}, fmt.Errorf("product %q not found", input.ProductID)
	}
	return product, nil
}
