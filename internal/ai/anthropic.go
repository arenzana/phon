// SPDX-License-Identifier: AGPL-3.0-or-later

package ai

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"phon/internal/store"
)

// price is USD per million tokens.
type price struct{ in, out, inLong, outLong float64 }

// prices for the models Phon may be configured with. A model not listed (a
// newer one "latest" switched to) is charged at its family's last known
// price and shown as estimated; one of no known family at the most
// expensive rate, so the spend limit is never undercounted.
var prices = map[string]price{
	"claude-fable-5-2":  {8, 40, 8, 40},
	"claude-opus-5-5":   {4, 20, 4, 20},
	"claude-sonnet-5-5": {2, 10, 2, 10},
	"claude-haiku-5-5":  {0.10, 0.50, 0.50, 2.50}, // above 100K prompt tokens: the long rate
}

var unknownPrice = price{10, 50, 10, 50}

// priceFor is a model's price, and whether it is an estimate (the model is
// not in the table).
func priceFor(model string) (price, bool) {
	if p, ok := prices[model]; ok {
		return p, false
	}
	if p, ok := prices[store.FamilyDefaults[store.ModelFamily(model)]]; ok {
		return p, true
	}
	return unknownPrice, true
}

// PriceEstimated says whether costs on a model are estimated: it is not in
// the price table.
func PriceEstimated(model string) bool {
	_, est := priceFor(model)
	return est
}

// costMicros is what a call cost in millionths of a dollar; batch calls are half price.
func costMicros(model string, in, out int64, batch bool) int64 {
	p, _ := priceFor(model)
	pi, po := p.in, p.out
	if in > 100_000 {
		pi, po = p.inLong, p.outLong
	}
	usd := (float64(in)*pi + float64(out)*po) / 1e6
	if batch {
		usd /= 2
	}
	return int64(usd*1e6 + 0.5)
}

// estimateMicros is a deliberately high guess of a call's cost before making
// it: about 3 characters a token, plus the output (thinking included).
func estimateMicros(model, prompt string, out int64, batch bool) int64 {
	return costMicros(model, int64(len(prompt)/3+500), out, batch)
}

// Effort per role, as measured: chapters at low scored better than the
// default and cost the same; sponsors keep the default (medium).
var effort = map[string]string{
	"chapters": "low",
	"sponsors": "medium",
}

// maxTokens per reply: room for the thinking and the JSON.
const maxTokens = 16000

func anthropicClient(key, baseURL string) anthropic.Client {
	opts := []option.RequestOption{option.WithAPIKey(key), option.WithRequestTimeout(10 * time.Minute)}
	if baseURL != "" {
		opts = append(opts, option.WithBaseURL(baseURL))
	}
	return anthropic.NewClient(opts...)
}

// The transcript goes in its own block, before the task. No cache_control:
// chapters and sponsors run on different models, so a cache write (1.25x)
// would never be read.
func userContent(transcript, task string) []anthropic.ContentBlockParamUnion {
	return []anthropic.ContentBlockParamUnion{
		anthropic.NewTextBlock("Transcript:\n\n" + transcript),
		anthropic.NewTextBlock(task),
	}
}

func outputConfig(role string) anthropic.OutputConfigParam {
	if e := effort[role]; e != "" {
		return anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(e)}
	}
	return anthropic.OutputConfigParam{}
}

// reply is a finished model answer.
type reply struct {
	Text    string
	In, Out int64
}

func messageReply(msg anthropic.Message) (reply, error) {
	r := reply{In: msg.Usage.InputTokens, Out: msg.Usage.OutputTokens}
	var b strings.Builder
	for _, c := range msg.Content {
		if t, ok := c.AsAny().(anthropic.TextBlock); ok {
			b.WriteString(t.Text)
		}
	}
	r.Text = b.String()
	switch msg.StopReason {
	case anthropic.StopReasonRefusal:
		return r, errors.New("ai: the model declined")
	case anthropic.StopReasonMaxTokens:
		return r, errors.New("ai: the reply hit max_tokens")
	}
	return r, nil
}

// complete runs one request now (the sponsors role: cheap, and useful while
// the episode is being listened to). A model Anthropic refuses as unknown or
// retired is recorded and the request made again on the family's latest.
func complete(ctx context.Context, c anthropic.Client, model, role, transcript, task string) (reply, error) {
	r, err := completeModel(ctx, c, model, role, transcript, task)
	if err != nil && r.In == 0 && modelGone(err) {
		if next := retireModel(model); next != "" {
			return completeModel(ctx, c, next, role, transcript, task)
		}
	}
	return r, err
}

// completeModel runs one request on exactly this model (no fallback: the
// canary tests the model itself).
func completeModel(ctx context.Context, c anthropic.Client, model, role, transcript, task string) (reply, error) {
	msg, err := c.Messages.New(ctx, anthropic.MessageNewParams{
		Model:        anthropic.Model(model),
		MaxTokens:    maxTokens,
		System:       []anthropic.TextBlockParam{{Text: systemPrompt}},
		Messages:     []anthropic.MessageParam{anthropic.NewUserMessage(userContent(transcript, task)...)},
		OutputConfig: outputConfig(role),
	})
	if err != nil {
		return reply{}, err
	}
	return messageReply(*msg)
}

// submitBatch sends one request through the Message Batches API (half price;
// the episode is playable before its chapters arrive anyway).
func submitBatch(ctx context.Context, c anthropic.Client, customID, model, role, transcript, task string) (string, error) {
	id, err := submitBatchModel(ctx, c, customID, model, role, transcript, task)
	if err != nil && modelGone(err) {
		if next := retireModel(model); next != "" {
			return submitBatchModel(ctx, c, customID, next, role, transcript, task)
		}
	}
	return id, err
}

func submitBatchModel(ctx context.Context, c anthropic.Client, customID, model, role, transcript, task string) (string, error) {
	b, err := c.Messages.Batches.New(ctx, anthropic.MessageBatchNewParams{
		Requests: []anthropic.MessageBatchNewParamsRequest{{
			CustomID: customID,
			Params: anthropic.MessageBatchNewParamsRequestParams{
				Model:        anthropic.Model(model),
				MaxTokens:    maxTokens,
				System:       []anthropic.TextBlockParam{{Text: systemPrompt}},
				Messages:     []anthropic.MessageParam{anthropic.NewUserMessage(userContent(transcript, task)...)},
				OutputConfig: outputConfig(role),
			},
		}},
	})
	if err != nil {
		return "", err
	}
	return b.ID, nil
}

// errPending means the batch has not ended yet.
var errPending = errors.New("ai: batch still processing")

// batchResult fetches the result of a one-request batch once it has ended.
func batchResult(ctx context.Context, c anthropic.Client, id string) (reply, error) {
	b, err := c.Messages.Batches.Get(ctx, id, anthropic.MessageBatchGetParams{})
	if err != nil {
		return reply{}, err
	}
	if b.ProcessingStatus != anthropic.MessageBatchProcessingStatusEnded {
		return reply{}, errPending
	}
	stream := c.Messages.Batches.ResultsStreaming(ctx, id, anthropic.MessageBatchResultsParams{})
	defer stream.Close()
	for stream.Next() {
		res := stream.Current()
		switch r := res.Result.AsAny().(type) {
		case anthropic.MessageBatchSucceededResult:
			return messageReply(r.Message)
		case anthropic.MessageBatchErroredResult:
			return reply{}, fmt.Errorf("ai: batch request failed: %s: %s", r.Error.Error.Type, r.Error.Error.Message)
		case anthropic.MessageBatchCanceledResult:
			return reply{}, errors.New("ai: batch request canceled")
		case anthropic.MessageBatchExpiredResult:
			return reply{}, errors.New("ai: batch request expired")
		}
	}
	if err := stream.Err(); err != nil {
		return reply{}, err
	}
	return reply{}, errors.New("ai: batch has no result")
}
