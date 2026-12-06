package ai

import (
	"context"
	"errors"
	"strings"
	"time"
)

// Evaluate keeps the evaluator's system policy out of caller-controlled chat
// history. It uses only the explicitly selected configured provider.
func (s *Service) Evaluate(ctx context.Context, system, data, provider, model, key string) (Response, error) {
	if provider == "" {
		if s.env("NVIDIA_API_KEY") != "" {
			provider = "nvidia"
		} else if s.env("OPENAI_API_KEY") != "" {
			provider = "openai"
		} else if s.rccURL() != "" {
			provider = "rcc"
		}
	}
	if model == "" {
		model = s.env("WEBMUX_EVALUATOR_MODEL")
	}
	if strings.ContainsAny(model, "\r\n\x00") || len(model) > 128 {
		return Response{}, errors.New("invalid evaluator model")
	}
	messages := []Message{{Role: "system", Content: system}, {Role: "user", Content: data}}
	if provider == "rcc" {
		if key != "" || model != "" {
			return Response{}, errors.New("RCC owns model and credential selection")
		}
		reply, err := s.rcc(ctx, messages)
		return Response{Reply: reply, Model: "rcc-brain", Source: "rcc", Timestamp: time.Now().UnixMilli()}, err
	}
	url := "https://api.openai.com/v1/chat/completions"
	switch provider {
	case "openai":
		if key == "" {
			key = s.env("OPENAI_API_KEY")
		}
		if model == "" {
			model = "gpt-4o-mini"
		}
	case "nvidia":
		url = "https://integrate.api.nvidia.com/v1/chat/completions"
		if key == "" {
			key = s.env("NVIDIA_API_KEY")
		}
		if model == "" {
			model = "meta/llama-3.1-70b-instruct"
		}
	default:
		return Response{}, errors.New("no evaluator provider configured")
	}
	if key == "" || strings.ContainsAny(key, "\r\n") {
		return Response{}, errors.New("evaluator credential unavailable")
	}
	private := *s
	private.client = s.credentialClient
	var result struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	err := private.post(ctx, url, key, map[string]any{"model": model, "messages": messages, "max_tokens": 2048, "temperature": 0.1}, 45*time.Second, "Evaluator provider", &result)
	if err != nil {
		return Response{}, err
	}
	if len(result.Choices) != 1 {
		return Response{}, errors.New("invalid evaluator response")
	}
	return Response{Reply: strings.ReplaceAll(result.Choices[0].Message.Content, key, "[redacted credential]"), Model: model, Source: provider, Timestamp: time.Now().UnixMilli()}, nil
}
