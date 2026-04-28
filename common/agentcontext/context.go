package agentcontext

import (
	"fmt"
	"strings"

	"github.com/cloudwego/eino/schema"
)

const DefaultRecentMessageLimit = 12

type RoleSpec struct {
	Name            string
	Mission         string
	SuccessCriteria []string
	Rules           []string
}

type Evidence struct {
	Source  string
	Content string
	Score   float64
}

type WorkingState struct {
	Conclusions []string
}

type BuildOptions struct {
	RoleSpec           RoleSpec
	Evidence           []Evidence
	WorkingState       WorkingState
	RecentMessageLimit int
}

func DefaultRoleSpec() RoleSpec {
	return RoleSpec{
		Name:    "GopherAI assistant",
		Mission: "Answer the user's current question by combining recent conversation history with just-in-time evidence.",
		SuccessCriteria: []string{
			"Directly solve the user's current task.",
			"Separate facts, inferences, and uncertainty.",
			"Use dynamic evidence only when it is relevant to the question.",
			"State evidence gaps clearly when retrieved evidence is insufficient.",
			"Keep the final answer concise and do not expose internal context sections.",
		},
		Rules: []string{
			"Fixed rules contain role, task, constraints, and success criteria.",
			"Dynamic evidence contains only retrieval, tool, or external system results.",
			"Working conclusions contain only intermediate judgments based on history and evidence.",
			"The final answer must focus on the user's question instead of repeating context blocks.",
		},
	}
}

func BuildMessages(history []*schema.Message, opts BuildOptions) []*schema.Message {
	if opts.RoleSpec.Name == "" {
		opts.RoleSpec = DefaultRoleSpec()
	}
	if opts.RecentMessageLimit <= 0 {
		opts.RecentMessageLimit = DefaultRecentMessageLimit
	}

	out := []*schema.Message{
		schema.SystemMessage(formatRoleSpec(opts.RoleSpec)),
	}
	if len(opts.Evidence) > 0 {
		out = append(out, schema.UserMessage(formatEvidence(opts.Evidence)))
	}
	if len(opts.WorkingState.Conclusions) > 0 {
		out = append(out, schema.AssistantMessage(formatWorkingState(opts.WorkingState), nil))
	}

	recent := recentMessages(history, opts.RecentMessageLimit)
	out = append(out, recent...)
	return out
}

func EvidenceFromDocuments(docs []*schema.Document) []Evidence {
	evidence := make([]Evidence, 0, len(docs))
	for i, doc := range docs {
		source := fmt.Sprintf("document_%d", i+1)
		if doc.MetaData != nil {
			if v, ok := doc.MetaData["source"]; ok {
				source = fmt.Sprintf("%v", v)
			}
		}
		score := 0.0
		if doc.MetaData != nil {
			if v, ok := doc.MetaData["score"].(float64); ok {
				score = v
			}
		}
		evidence = append(evidence, Evidence{
			Source:  source,
			Content: doc.Content,
			Score:   score,
		})
	}
	return evidence
}

func ToolEvidence(toolName string, args map[string]interface{}, result string) Evidence {
	return Evidence{
		Source:  fmt.Sprintf("mcp:%s args=%v", toolName, args),
		Content: result,
	}
}

func formatRoleSpec(spec RoleSpec) string {
	var b strings.Builder
	b.WriteString("[FIXED RULES]\n")
	b.WriteString("Role: ")
	b.WriteString(spec.Name)
	b.WriteString("\nCurrent task: ")
	b.WriteString(spec.Mission)
	b.WriteString("\nSuccess criteria:\n")
	writeList(&b, spec.SuccessCriteria)
	b.WriteString("Fixed constraints:\n")
	writeList(&b, spec.Rules)
	return strings.TrimSpace(b.String())
}

func formatEvidence(evidence []Evidence) string {
	var b strings.Builder
	b.WriteString("[DYNAMIC EVIDENCE]\n")
	b.WriteString("The following items were retrieved just in time. Use only relevant evidence and call out conflicts when needed.\n")
	for i, item := range evidence {
		b.WriteString(fmt.Sprintf("\n[%d] source=%s", i+1, item.Source))
		if item.Score != 0 {
			b.WriteString(fmt.Sprintf(" score=%.4f", item.Score))
		}
		b.WriteString("\n")
		b.WriteString(strings.TrimSpace(item.Content))
		b.WriteString("\n")
	}
	return strings.TrimSpace(b.String())
}

func formatWorkingState(state WorkingState) string {
	var b strings.Builder
	b.WriteString("[WORKING CONCLUSIONS]\n")
	writeList(&b, state.Conclusions)
	return strings.TrimSpace(b.String())
}

func writeList(b *strings.Builder, items []string) {
	for _, item := range items {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		b.WriteString("- ")
		b.WriteString(item)
		b.WriteString("\n")
	}
}

func recentMessages(history []*schema.Message, limit int) []*schema.Message {
	start := 0
	if len(history) > limit {
		start = len(history) - limit
	}
	recent := make([]*schema.Message, 0, len(history)-start)
	for _, msg := range history[start:] {
		if msg == nil || strings.TrimSpace(msg.Content) == "" {
			continue
		}
		copied := *msg
		recent = append(recent, &copied)
	}
	return recent
}
