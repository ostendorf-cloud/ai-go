// SPDX-License-Identifier: Apache-2.0

package ai_test

import (
	"context"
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
