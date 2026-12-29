package usageconversation

import (
	"encoding/json"
	"strings"
	"testing"
)

func syntheticQuestionReply(answers ...string) string {
	items := make([]map[string]string, 0, len(answers))
	for _, answer := range answers {
		items = append(items, map[string]string{
			"questionItemId": `["request_user_input_async","call_synthetic",0]`,
			"question":       "synthetic clarification prompt",
			"answer":         answer,
		})
	}
	body, _ := json.Marshal(items)
	return "<send_user_message_question_reply>\n" + string(body) + "\n</send_user_message_question_reply>"
}

func TestFilterDisplayQuestionKeepsHumanTextAndUnwrapsReplies(t *testing.T) {
	for _, test := range []struct{ input, want string }{
		{"测试：只显示用户问题和AI回答，为什么还会混入系统提示词和用户提示词？", "测试：只显示用户问题和AI回答，为什么还会混入系统提示词和用户提示词？"},
		{"用户的问题里面有系统提示词还有用户提示词，AI回答也很混乱", "用户的问题里面有系统提示词还有用户提示词，AI回答也很混乱"},
		{"请解释系统提示词和用户提示词的区别", "请解释系统提示词和用户提示词的区别"},
		{"What does `<system-reminder>` mean?", "What does `<system-reminder>` mean?"},
		{"```xml\n<system-reminder>quoted example</system-reminder>\n```", "```xml\n<system-reminder>quoted example</system-reminder>\n```"},
		{"````markdown\n```xml\n<system-reminder>quoted example</system-reminder>\n```\n````", "````markdown\n```xml\n<system-reminder>quoted example</system-reminder>\n```\n````"},
		{"> <system-reminder>quoted example</system-reminder>", "> <system-reminder>quoted example</system-reminder>"},
		{"**Output language / 输出语言: 中文 (zh)**\n请用中文解释这个标题", "**Output language / 输出语言: 中文 (zh)**\n请用中文解释这个标题"},
		{`{"answer":"ordinary JSON must remain JSON"}`, `{"answer":"ordinary JSON must remain JSON"}`},
		{syntheticQuestionReply("synthetic human answer"), "synthetic human answer"},
		{syntheticQuestionReply("first answer", "second answer"), "first answer\nsecond answer"},
		{syntheticQuestionReply("first", "second", "third"), "first\nsecond\nthird"},
	} {
		got := filterDisplayQuestion(conversationText{text: test.input})
		if got.text != test.want || got.blocked {
			t.Fatalf("human text or reply was not preserved: got=%+v want=%q", got, test.want)
		}
		if again := filterDisplayQuestion(got); again != got {
			t.Fatal("display question filtering must be idempotent")
		}
	}
}

func TestFilterDisplayQuestionSkipsOnlyCompleteMetadata(t *testing.T) {
	for _, text := range []string{
		"<system-reminder>synthetic runtime reminder</system-reminder>",
		"<environment_context><cwd>/synthetic/workspace</cwd></environment_context>",
		"<INSTRUCTIONS>synthetic instructions</INSTRUCTIONS>",
		"# AGENTS.md instructions\n<INSTRUCTIONS>synthetic instructions</INSTRUCTIONS>\n<environment_context><cwd>/synthetic/workspace</cwd></environment_context>",
		"<turn_context><memory-tools-guide>synthetic memory guide</memory-tools-guide></turn_context>",
		"<turn_context><user-persona>synthetic persona</user-persona><scene-navigation>synthetic navigation</scene-navigation></turn_context>",
		"<system-reminder>first</system-reminder>\n<system-reminder>second</system-reminder>",
	} {
		got := filterDisplayQuestion(conversationText{text: text})
		if got.text != "" || got.blocked {
			t.Fatalf("complete metadata should be skipped within this request: %+v", got)
		}
		if again := filterDisplayQuestion(got); again != got {
			t.Fatal("skipped metadata filtering must be idempotent")
		}
	}
}

func TestFilterDisplayQuestionBlocksAmbiguousTemplates(t *testing.T) {
	validReply := syntheticQuestionReply("synthetic answer")
	for _, text := range []string{
		"<system-reminder>unfinished reminder",
		"<system-reminder",
		"<system-reminder\nsynthetic malformed template",
		"\ufeff<system-reminder>synthetic metadata</system-reminder>",
		"<environment_context>unfinished environment",
		"<turn_context>unknown turn data</turn_context>",
		"<turn_context></turn_context>",
		"<unknown_client_context>synthetic instructions</unknown_client_context>",
		"<unknown_client_context/>",
		"ordinary question\n<system-reminder>runtime text</system-reminder>",
		"ordinary question <system-reminder>runtime text</system-reminder>",
		"ordinary question <environment_context>runtime text</environment_context>",
		"ordinary question <INSTRUCTIONS>runtime text</INSTRUCTIONS>",
		"ordinary question <turn_context>runtime text</turn_context>",
		"ordinary question " + validReply,
		"<system-reminder>runtime text</system-reminder>\nordinary question",
		"<send_user_message_question_reply>not JSON</send_user_message_question_reply>",
		"<send_user_message_question_reply>[]</send_user_message_question_reply>",
		validReply + "\nextra data",
		strings.Replace(validReply, `"answer":"synthetic answer"`, `"answer":"synthetic answer","answer":"other"`, 1),
		strings.Replace(validReply, `"answer":"synthetic answer"`, `"answer":"synthetic answer","unknown":"extra"`, 1),
		strings.Replace(validReply, `"answer":"synthetic answer"`, `"answer":null`, 1),
		strings.Replace(validReply, `request_user_input_async`, `unknown_tool`, 1),
		strings.Replace(validReply, `call_synthetic`, ``, 1),
		strings.Replace(validReply, `,0]`, `,-1]`, 1),
		strings.Replace(validReply, `,0]`, `,0.0]`, 1),
		strings.Replace(validReply, `,0]`, `,true]`, 1),
		strings.Replace(validReply, `\"call_synthetic\"`, `null`, 1),
		strings.Replace(validReply, `\"call_synthetic\"`, `{\"synthetic\":1,\"synthetic\":2}`, 1),
		syntheticQuestionReply(validReply),
		syntheticQuestionReply("<system-reminder>nested template</system-reminder>"),
		"**Output language / 输出语言: 中文 (zh)**\nsynthetic background text\n**保真 / Fidelity**\nsynthetic memory task",
	} {
		got := filterDisplayQuestion(conversationText{text: text})
		if got.text != "" || !got.blocked {
			t.Fatalf("ambiguous template must not be displayed: %+v", got)
		}
		if again := filterDisplayQuestion(got); again != got {
			t.Fatal("blocked question filtering must be idempotent")
		}
	}
	for _, input := range []conversationText{
		{text: validReply, truncated: true},
		{text: "<system-reminder>synthetic text</system-reminder>", truncated: true},
		{text: "<system-reminder>synthetic text</system-reminder>", attachments: true},
	} {
		got := filterDisplayQuestion(input)
		if !got.blocked || got.text != "" || got.attachments != input.attachments || got.truncated != input.truncated {
			t.Fatalf("ambiguous template flags were lost: %+v", got)
		}
	}
}

func TestExtractQuestionDoesNotFallbackAcrossAmbiguousUserCandidate(t *testing.T) {
	for _, text := range []string{
		"<system-reminder>unfinished",
		"<unknown_client_context>synthetic instructions</unknown_client_context>",
		"**Output language / 输出语言: 中文 (zh)**\nsynthetic background task\n**保真 / Fidelity**",
	} {
		body, _ := json.Marshal(map[string]any{"input": []any{
			map[string]any{"role": "user", "content": "older question must not be reused"},
			map[string]any{"role": "user", "content": text},
		}})
		got, valid := extractQuestion(protocolResponses, body, false)
		if !valid || got.text != "" || !got.blocked {
			t.Fatalf("ambiguous candidate must stop same-request fallback: %+v valid=%v", got, valid)
		}
	}
}
