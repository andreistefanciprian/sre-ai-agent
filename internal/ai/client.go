package ai

import (
"bytes"
"context"
"encoding/json"
"fmt"
"io"
"net/http"
"os"
"time"

corev1 "k8s.io/api/core/v1"
)

// Client represents an AI client for generating pod issue analysis
type Client struct {
apiKey  string
baseURL string
model   string
timeout time.Duration
client  *http.Client
}

// NewClient creates a new AI client
func NewClient() (*Client, error) {
apiKey := os.Getenv("OPENAI_API_KEY")
if apiKey == "" {
return nil, fmt.Errorf("OPENAI_API_KEY environment variable not set")
}

baseURL := os.Getenv("OPENAI_BASE_URL")
if baseURL == "" {
baseURL = "https://api.openai.com/v1"
}

model := os.Getenv("OPENAI_MODEL")
if model == "" {
model = "gpt-4o-mini"
}

return &Client{
apiKey:  apiKey,
baseURL: baseURL,
model:   model,
timeout: 30 * time.Second,
client:  &http.Client{Timeout: 30 * time.Second},
}, nil
}

// NewClientFromEnv creates an AI client from environment variables
// Returns nil if OPENAI_API_KEY is not set (AI analysis disabled)
func NewClientFromEnv() *Client {
client, err := NewClient()
if err != nil {
return nil
}
return client
}

// Analysis represents the AI-generated analysis of a pod issue
type Analysis struct {
Summary    string   `json:"summary"`
RootCauses []string `json:"root_causes"`
}

// AnalyzePodIssue uses AI to analyze a pod issue and generate insights
func (c *Client) AnalyzePodIssue(pod *corev1.Pod, issues []string) (*Analysis, error) {
if c == nil {
return nil, fmt.Errorf("AI client not initialized")
}

// Build context for the AI
prompt := c.buildPrompt(pod, issues)

// Call OpenAI API
response, err := c.callOpenAI(prompt)
if err != nil {
return nil, fmt.Errorf("failed to call OpenAI API: %v", err)
}

return response, nil
}

// buildPrompt creates a detailed prompt for the AI
func (c *Client) buildPrompt(pod *corev1.Pod, issues []string) string {
var prompt bytes.Buffer

prompt.WriteString("You are an expert Kubernetes SRE analyzing a pod issue. ")
prompt.WriteString("Provide a concise analysis in JSON format with two fields:\n")
prompt.WriteString("1. 'summary': A single sentence (max 150 chars) describing the problem\n")
prompt.WriteString("2. 'root_causes': An array of 1-3 probable root causes (each max 200 chars)\n\n")

prompt.WriteString("Pod Information:\n")
prompt.WriteString(fmt.Sprintf("- Name: %s\n", pod.Name))
prompt.WriteString(fmt.Sprintf("- Namespace: %s\n", pod.Namespace))
prompt.WriteString(fmt.Sprintf("- Phase: %s\n", pod.Status.Phase))
if pod.Status.Reason != "" {
prompt.WriteString(fmt.Sprintf("- Reason: %s\n", pod.Status.Reason))
}
if pod.Status.Message != "" {
prompt.WriteString(fmt.Sprintf("- Message: %s\n", pod.Status.Message))
}

// Container information
if len(pod.Spec.Containers) > 0 {
prompt.WriteString("\nContainers:\n")
for _, container := range pod.Spec.Containers {
prompt.WriteString(fmt.Sprintf("- %s (image: %s)\n", container.Name, container.Image))
}
}

// Container statuses
if len(pod.Status.ContainerStatuses) > 0 {
prompt.WriteString("\nContainer Statuses:\n")
for _, cs := range pod.Status.ContainerStatuses {
prompt.WriteString(fmt.Sprintf("- %s: Ready=%v, Restarts=%d\n", cs.Name, cs.Ready, cs.RestartCount))
if cs.State.Waiting != nil {
prompt.WriteString(fmt.Sprintf("  Waiting: %s\n", cs.State.Waiting.Reason))
if cs.State.Waiting.Message != "" {
prompt.WriteString(fmt.Sprintf("  Message: %s\n", cs.State.Waiting.Message))
}
}
if cs.State.Terminated != nil {
prompt.WriteString(fmt.Sprintf("  Terminated: %s (exit code: %d)\n",
cs.State.Terminated.Reason, cs.State.Terminated.ExitCode))
}
}
}

// Detected issues
prompt.WriteString("\nDetected Issues:\n")
for i, issue := range issues {
prompt.WriteString(fmt.Sprintf("%d. %s\n", i+1, issue))
}

prompt.WriteString("\nProvide your analysis as a JSON object with 'summary' and 'root_causes' fields.")

return prompt.String()
}

// OpenAI API request/response structures
type openAIRequest struct {
Model    string          `json:"model"`
Messages []openAIMessage `json:"messages"`
}

type openAIMessage struct {
Role    string `json:"role"`
Content string `json:"content"`
}

type openAIResponse struct {
Choices []struct {
Message openAIMessage `json:"message"`
} `json:"choices"`
Error *struct {
Message string `json:"message"`
Type    string `json:"type"`
} `json:"error,omitempty"`
}

// callOpenAI makes a request to the OpenAI API
func (c *Client) callOpenAI(prompt string) (*Analysis, error) {
ctx, cancel := context.WithTimeout(context.Background(), c.timeout)
defer cancel()

reqBody := openAIRequest{
Model: c.model,
Messages: []openAIMessage{
{
Role:    "user",
Content: prompt,
},
},
}

jsonData, err := json.Marshal(reqBody)
if err != nil {
return nil, fmt.Errorf("failed to marshal request: %v", err)
}

req, err := http.NewRequestWithContext(ctx, "POST", c.baseURL+"/chat/completions", bytes.NewBuffer(jsonData))
if err != nil {
return nil, fmt.Errorf("failed to create request: %v", err)
}

req.Header.Set("Content-Type", "application/json")
req.Header.Set("Authorization", "Bearer "+c.apiKey)

resp, err := c.client.Do(req)
if err != nil {
return nil, fmt.Errorf("failed to send request: %v", err)
}
defer resp.Body.Close()

body, err := io.ReadAll(resp.Body)
if err != nil {
return nil, fmt.Errorf("failed to read response: %v", err)
}

if resp.StatusCode != http.StatusOK {
return nil, fmt.Errorf("OpenAI API error (status %d): %s", resp.StatusCode, string(body))
}

var apiResp openAIResponse
if err := json.Unmarshal(body, &apiResp); err != nil {
return nil, fmt.Errorf("failed to parse response: %v", err)
}

if apiResp.Error != nil {
return nil, fmt.Errorf("OpenAI API error: %s", apiResp.Error.Message)
}

if len(apiResp.Choices) == 0 {
return nil, fmt.Errorf("no response from OpenAI")
}

// Parse the analysis from the response
content := apiResp.Choices[0].Message.Content

// Try to extract JSON from the response
var analysis Analysis
if err := json.Unmarshal([]byte(content), &analysis); err != nil {
// If direct unmarshal fails, try to find JSON in the response
start := bytes.Index([]byte(content), []byte("{"))
end := bytes.LastIndex([]byte(content), []byte("}"))
if start >= 0 && end > start {
jsonContent := content[start : end+1]
if err := json.Unmarshal([]byte(jsonContent), &analysis); err != nil {
return nil, fmt.Errorf("failed to parse AI response: %v", err)
}
} else {
return nil, fmt.Errorf("failed to parse AI response: no JSON found")
}
}

return &analysis, nil
}
