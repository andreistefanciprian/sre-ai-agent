package agent

import (
	"context"
	"fmt"
	"os"

	"github.com/openai/openai-go"
	"github.com/openai/openai-go/option"
)

// Client wraps the OpenAI client for LLM analysis
type Client struct {
	client openai.Client
	model  string
}

// NewClient creates a new OpenAI client
// apiKey: OpenAI API key (required)
// model: Model to use (e.g., "gpt-4", "gpt-4o", "gpt-3.5-turbo")
func NewClient(apiKey, model string) (*Client, error) {
	if apiKey == "" {
		return nil, fmt.Errorf("OpenAI API key is required (set OPENAI_API_KEY environment variable)")
	}
	if model == "" {
		model = "gpt-4o" // default model
	}

	client := openai.NewClient(
		option.WithAPIKey(apiKey),
	)

	return &Client{
		client: client,
		model:  model,
	}, nil
}

// NewClientFromEnv creates a client using environment variables
// Environment variables:
//   - OPENAI_API_KEY: OpenAI API key (required)
//   - OPENAI_MODEL: Model to use (optional, defaults to "gpt-4o")
func NewClientFromEnv() (*Client, error) {
	apiKey := os.Getenv("OPENAI_API_KEY")
	model := os.Getenv("OPENAI_MODEL")

	return NewClient(apiKey, model)
}

// ChatCompletion sends a message to the LLM and returns the response
func (c *Client) ChatCompletion(ctx context.Context, systemPrompt, userMessage string) (string, error) {
	messages := []openai.ChatCompletionMessageParamUnion{
		openai.SystemMessage(systemPrompt),
		openai.UserMessage(userMessage),
	}

	resp, err := c.client.Chat.Completions.New(ctx, openai.ChatCompletionNewParams{
		Model:    openai.ChatModel(c.model),
		Messages: messages,
	})
	if err != nil {
		return "", fmt.Errorf("chat completion failed: %w", err)
	}

	if len(resp.Choices) == 0 {
		return "", fmt.Errorf("no response from LLM")
	}

	return resp.Choices[0].Message.Content, nil
}

// GetModel returns the configured model
func (c *Client) GetModel() string {
	return c.model
}
