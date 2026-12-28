// SPDX-License-Identifier: Apache-2.0

package ai_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/ostendorf-cloud/ai-go"
)

func ExampleService_Complete() {
	script := &ai.Script{Steps: []ai.Step{{Result: ai.Result{Answer: "Blue", Finish: ai.Finished}}}}
	service, err := ai.New(ai.Config{
		Operator: &ai.Credentials{
			Model: ai.Model{Provider: ai.OpenAI, Endpoint: "https://model.example/v1", Name: "demo"},
			Key:   ai.NewSecret("offline"),
		},
		Executor: script,
	}, nil, ai.Secret{})
	if err != nil {
		panic(err)
	}
	result, err := service.Complete(context.Background(), "demo", ai.Request{
		Messages:  []ai.Message{{Role: "user", Content: "Name a color."}},
		MaxTokens: 10,
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(result.Answer)
	// Output: Blue
}

func ExampleService_Complete_tools() {
	ctx := context.Background()
	const subject = "demo"
	script := &ai.Script{Steps: []ai.Step{
		{Result: ai.Result{Finish: ai.ToolRequested, ToolCalls: []ai.ToolCall{
			{ID: "a", Name: "stock", Arguments: json.RawMessage(`{"item":"pen"}`)},
		}}},
		{Result: ai.Result{Finish: ai.Finished, Answer: "Three pens remain."}},
	}}
	service, err := ai.New(ai.Config{
		Operator: &ai.Credentials{
			Model: ai.Model{Provider: ai.OpenAI, Endpoint: "https://model.example/v1", Name: "demo"},
			Key:   ai.NewSecret("offline"),
		},
		Executor: script,
	}, nil, ai.Secret{})
	if err != nil {
		panic(err)
	}

	request := ai.Request{
		Messages:  []ai.Message{{Role: "user", Content: "How many pens remain?"}},
		Tools:     []ai.Tool{{Name: "stock", Fields: map[string]string{"item": "string"}}},
		MaxTokens: 100,
	}
	result, err := service.Complete(ctx, subject, request)
	if err != nil {
		panic(err)
	}
	if result.Finish != ai.ToolRequested || len(result.ToolCalls) != 1 {
		return
	}
	call := result.ToolCalls[0]
	var args map[string]string
	if call.Name != "stock" || json.Unmarshal(call.Arguments, &args) != nil || len(args) != 1 || args["item"] != "pen" {
		return
	}

	// Only the demo subject may read pen stock.
	allowed := map[string]string{"demo": "pen"}
	if allowed[subject] != args["item"] {
		return
	}
	stock := map[string]int{"pen": 3}
	request.Messages = append(request.Messages,
		ai.Message{Role: "assistant", Content: result.Answer, ToolCalls: result.ToolCalls},
		ai.Message{Role: "tool", ToolCallID: call.ID, Content: fmt.Sprint(stock[args["item"]])},
	)
	request.Tools = nil
	final, err := service.Complete(ctx, subject, request)
	if err != nil {
		panic(err)
	}
	fmt.Println(final.Answer)
	// Output: Three pens remain.
}

// offlineBudget stands in for a durable store in this example.
type offlineBudget struct{ pending bool }

func (b *offlineBudget) Reserve(_ context.Context, subject string, source ai.Source, estimate int64, limits ai.Limits) (string, error) {
	if subject != "demo" || source != ai.Operator || limits.Subject == nil || estimate > *limits.Subject || b.pending {
		return "", ai.ErrOperatorLimit
	}
	b.pending = true
	return "example", nil
}

func (b *offlineBudget) Settle(_ context.Context, subject, id string, u ai.Usage) error {
	if subject != "demo" || id != "example" || u.Input == nil || u.Output == nil {
		return ai.ErrAccounting
	}
	b.pending = false
	return nil
}

func ExampleService_CompleteWithReservation() {
	store := &offlineBudget{}
	limit := int64(1000)
	script := &ai.Script{Steps: []ai.Step{{Err: ai.ErrTransport}}}
	service, err := ai.NewWithAdmission(ai.Config{
		Operator: &ai.Credentials{Model: ai.Model{Provider: ai.OpenAI, Endpoint: "https://model.example/v1", Name: "demo"}, Key: ai.NewSecret("offline")},
		Executor: script,
	}, nil, ai.Secret{}, ai.Admission{OperatorSubjects: []string{"demo"}, OperatorLimit: &limit, Store: store})
	if err != nil {
		panic(err)
	}
	_, id, err := service.CompleteWithReservation(context.Background(), "demo", ai.Request{
		Messages: []ai.Message{{Role: "user", Content: "Name a color."}}, MaxTokens: 10,
	})
	if id != "" && errors.Is(err, ai.ErrTransport) {
		// Later, after the provider confirms both counts, settle only the hold.
		input, output := 12, 2
		if err := store.Settle(context.Background(), "demo", id, ai.Usage{Input: &input, Output: &output}); err != nil {
			panic(err)
		}
	}
	fmt.Println(len(script.Calls), store.pending)
	// Output: 1 false
}

func ExampleService_CheckCapability() {
	input, output := 32, 6
	script := &ai.Script{Steps: []ai.Step{{Result: ai.Result{
		Finish: ai.Finished, Answer: `{"value":7}`,
		Usage: ai.Usage{Input: &input, Output: &output},
	}}}}
	service, err := ai.New(ai.Config{
		Operator: &ai.Credentials{
			Model: ai.Model{Provider: ai.OpenAI, Endpoint: "https://model.example/v1", Name: "demo"},
			Key:   ai.NewSecret("offline"),
		},
		Executor: script,
	}, nil, ai.Secret{})
	if err != nil {
		panic(err)
	}
	// The app has already authorized this subject.
	d, err := service.CheckCapability(context.Background(), "demo", ai.CapabilityJSONSchema, 0)
	fmt.Println(d.Status)
	if d.Usage.Input != nil && d.Usage.Output != nil {
		fmt.Println(*d.Usage.Input, *d.Usage.Output)
	}
	if err != nil || d.Status != ai.Supported || d.Usage.Output == nil {
		return
	}
	// Check tools separately only if the app needs them and permits another charge.
	fmt.Println("Schema support is enough for this task.")
	// Output:
	// supported
	// 32 6
	// Schema support is enough for this task.
}
