package aihelper

import (
	"GopherAI/common/agentcontext"
	"GopherAI/common/rag"
	"GopherAI/config"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/cloudwego/eino-ext/components/model/ollama"
	"github.com/cloudwego/eino-ext/components/model/openai"
	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/schema"
	"github.com/mark3labs/mcp-go/client"
	"github.com/mark3labs/mcp-go/client/transport"
	"github.com/mark3labs/mcp-go/mcp"
)

type StreamCallback func(msg string)

// AIModel 定义AI模型接口
type AIModel interface {
	GenerateResponse(ctx context.Context, messages []*schema.Message) (*schema.Message, error)
	StreamResponse(ctx context.Context, messages []*schema.Message, cb StreamCallback) (string, error)
	GetModelType() string
}

// =================== OpenAI 实现 ===================
type OpenAIModel struct {
	llm model.ToolCallingChatModel
}

// func NewOpenAIModel(ctx context.Context) (*OpenAIModel, error) {
// 	key := os.Getenv("OPENAI_API_KEY")
// 	modelName := os.Getenv("OPENAI_MODEL_NAME")
// 	baseURL := os.Getenv("OPENAI_BASE_URL")

// 	llm, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
// 		BaseURL: baseURL,
// 		Model:   modelName,
// 		APIKey:  key,
// 	})
// 	if err != nil {
// 		return nil, fmt.Errorf("create openai model failed: %v", err)
// 	}
// 	return &OpenAIModel{llm: llm}, nil
// }

func NewOpenAIModel(ctx context.Context) (*OpenAIModel, error) {
	conf := config.GetConfig()
	key := conf.OpenAIApiKey
	modelName := conf.OpenAIModelType
	baseURL := conf.OpenAIBaseURL

	// 允许环境变量覆盖配置，便于本地调试或临时切换
	if envKey := os.Getenv("OPENAI_API_KEY"); envKey != "" {
		key = envKey
	}
	if envModel := os.Getenv("OPENAI_MODEL_NAME"); envModel != "" {
		modelName = envModel
	}
	if envBaseURL := os.Getenv("OPENAI_BASE_URL"); envBaseURL != "" {
		baseURL = envBaseURL
	}

	// 配置代理
	proxyURL := os.Getenv("HTTP_PROXY")
	if proxyURL == "" {
		proxyURL = os.Getenv("HTTPS_PROXY")
	}

	var httpClient *http.Client
	if proxyURL != "" {
		proxy, err := url.Parse(proxyURL)
		if err != nil {
			log.Printf("Failed to parse proxy URL: %v", err)
		} else {
			httpClient = &http.Client{
				Transport: &http.Transport{
					Proxy: http.ProxyURL(proxy),
				},
				Timeout: 60 * time.Second,
			}
		}
	}

	// 创建配置
	config := &openai.ChatModelConfig{
		BaseURL: baseURL,
		Model:   modelName,
		APIKey:  key,
	}

	// 如果设置了代理，添加 HTTP 客户端
	if httpClient != nil {
		config.HTTPClient = httpClient
	}

	llm, err := openai.NewChatModel(ctx, config)
	if err != nil {
		return nil, fmt.Errorf("create openai model failed: %v", err)
	}
	return &OpenAIModel{llm: llm}, nil
}

func (o *OpenAIModel) GenerateResponse(ctx context.Context, messages []*schema.Message) (*schema.Message, error) {
	log.Printf("Using OpenAI model for GenerateResponse")
	resp, err := o.llm.Generate(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}))
	if err != nil {
		return nil, fmt.Errorf("openai generate failed: %v", err)
	}
	return resp, nil
}

func (o *OpenAIModel) StreamResponse(ctx context.Context, messages []*schema.Message, cb StreamCallback) (string, error) {
	log.Printf("Using OpenAI model for StreamResponse")
	stream, err := o.llm.Stream(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}))
	if err != nil {
		return "", fmt.Errorf("openai stream failed: %v", err)
	}
	defer stream.Close()
	// strings.Builder 是 Go 里 专门用来高效拼接字符串的工具。
	// 创建一个字符串构建器，用来不断追加字符串，最后一次性生成完整字符串。
	var fullResp strings.Builder

	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("openai stream recv failed: %v", err)
		}
		if len(msg.Content) > 0 {
			fullResp.WriteString(msg.Content) // 聚合

			cb(msg.Content) // 实时调用cb函数，方便主动发送给前端
		}
	}

	return fullResp.String(), nil //返回完整内容，方便后续存储
}

func (o *OpenAIModel) GetModelType() string { return "1" }

// =================== Ollama 实现 ===================

// OllamaModel Ollama模型实现
type OllamaModel struct {
	llm model.ToolCallingChatModel
}

func NewOllamaModel(ctx context.Context, baseURL, modelName string) (*OllamaModel, error) {
	llm, err := ollama.NewChatModel(ctx, &ollama.ChatModelConfig{
		BaseURL: baseURL,
		Model:   modelName,
	})
	if err != nil {
		return nil, fmt.Errorf("create ollama model failed: %v", err)
	}
	return &OllamaModel{llm: llm}, nil
}

func (o *OllamaModel) GenerateResponse(ctx context.Context, messages []*schema.Message) (*schema.Message, error) {
	resp, err := o.llm.Generate(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}))
	if err != nil {
		return nil, fmt.Errorf("ollama generate failed: %v", err)
	}
	return resp, nil
}

func (o *OllamaModel) StreamResponse(ctx context.Context, messages []*schema.Message, cb StreamCallback) (string, error) {
	stream, err := o.llm.Stream(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}))
	if err != nil {
		return "", fmt.Errorf("ollama stream failed: %v", err)
	}
	defer stream.Close()
	var fullResp strings.Builder
	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("openai stream recv failed: %v", err)
		}
		if len(msg.Content) > 0 {
			fullResp.WriteString(msg.Content) // 聚合
			cb(msg.Content)                   // 实时调用cb函数，方便主动发送给前端
		}
	}
	return fullResp.String(), nil //返回完整内容，方便后续存储
}

func (o *OllamaModel) GetModelType() string { return "4" }

// =================== RAG 实现 ===================
type AliRAGModel struct {
	llm      model.ToolCallingChatModel
	username string // 用于获取用户的文档
}

func NewAliRAGModel(ctx context.Context, username string) (*AliRAGModel, error) {
	conf := config.GetConfig()
	key := conf.OpenAIApiKey
	modelName := conf.RagModelConfig.RagChatModelName
	baseURL := conf.RagModelConfig.RagBaseUrl

	llm, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL: baseURL,
		Model:   modelName,
		APIKey:  key,
	})
	if err != nil {
		return nil, fmt.Errorf("create ali rag model failed: %v", err)
	}
	return &AliRAGModel{
		llm:      llm,
		username: username,
	}, nil
}

func (o *AliRAGModel) GenerateResponse(ctx context.Context, messages []*schema.Message) (*schema.Message, error) {
	if len(messages) == 0 {
		return nil, fmt.Errorf("no messages provided")
	}
	// 1. 创建 RAG 查询器
	log.Printf("Using AliRAGModel model for GenerateResponse")
	ragQuery, err := rag.NewRAGQuery(ctx, o.username)
	if err != nil {
		log.Printf("Failed to create RAG query (user may not have uploaded file): %v", err)
		// 如果用户没有上传文件，直接使用原始问题
		resp, err := o.llm.Generate(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}))
		if err != nil {
			return nil, fmt.Errorf("ali rag generate failed: %v", err)
		}
		return resp, nil
	}

	// 2. 获取用户最后一条消息作为查询
	if len(messages) == 0 {
		return nil, fmt.Errorf("no messages provided")
	}
	lastMessage := messages[len(messages)-1]
	query := lastMessage.Content

	// 3. 检索相关文档
	docs, err := ragQuery.RetrieveDocuments(ctx, query)
	if err != nil {
		log.Printf("Failed to retrieve documents: %v", err)
		// 检索失败，使用原始问题
		resp, err := o.llm.Generate(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}))
		if err != nil {
			return nil, fmt.Errorf("ali rag generate failed: %v", err)
		}
		return resp, nil
	}

	// 4. 构建包含检索结果的提示词
	ragPrompt := rag.BuildRAGPrompt(query, docs)
	log.Printf("ragPrompt:= %s \n", ragPrompt)

	// 5. 替换最后一条消息为 RAG 提示词
	ragMessages := make([]*schema.Message, len(messages))
	copy(ragMessages, messages)
	ragMessages[len(ragMessages)-1] = &schema.Message{
		Role:    schema.User,
		Content: ragPrompt,
	}
	evidence := agentcontext.EvidenceFromDocuments(docs)
	ragMessages = agentcontext.BuildMessages(messages, agentcontext.BuildOptions{
		Evidence: evidence,
		WorkingState: agentcontext.WorkingState{
			Conclusions: []string{fmt.Sprintf("Retrieved %d just-in-time evidence items for the current question.", len(evidence))},
		},
	})

	// 6. 调用 LLM 生成回答
	resp, err := o.llm.Generate(ctx, ragMessages)
	if err != nil {
		return nil, fmt.Errorf("ali rag generate failed: %v", err)
	}
	return resp, nil
}

func (o *AliRAGModel) StreamResponse(ctx context.Context, messages []*schema.Message, cb StreamCallback) (string, error) {
	log.Printf("Using AliRAGModel model for StreamResponse")
	if len(messages) == 0 {
		return "", fmt.Errorf("no messages provided")
	}
	// 1. 创建 RAG 查询器
	ragQuery, err := rag.NewRAGQuery(ctx, o.username)
	if err != nil {
		log.Printf("Failed to create RAG query (user may not have uploaded file): %v", err)
		// 如果用户没有上传文件，直接使用原始问题
		return o.streamWithoutRAG(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}), cb)
	}

	// 2. 获取用户最后一条消息作为查询
	if len(messages) == 0 {
		return "", fmt.Errorf("no messages provided")
	}
	lastMessage := messages[len(messages)-1]
	query := lastMessage.Content

	// 3. 检索相关文档
	docs, err := ragQuery.RetrieveDocuments(ctx, query)
	if err != nil {
		log.Printf("Failed to retrieve documents: %v", err)
		// 检索失败，使用原始问题
		return o.streamWithoutRAG(ctx, agentcontext.BuildMessages(messages, agentcontext.BuildOptions{}), cb)
	}

	// 4. 构建包含检索结果的提示词
	ragPrompt := rag.BuildRAGPrompt(query, docs)
	log.Printf("ragPrompt:= %s \n", ragPrompt)

	// 5. 替换最后一条消息为 RAG 提示词
	ragMessages := make([]*schema.Message, len(messages))
	copy(ragMessages, messages)
	ragMessages[len(ragMessages)-1] = &schema.Message{
		Role:    schema.User,
		Content: ragPrompt,
	}

	// 6. 流式调用 LLM
	evidence := agentcontext.EvidenceFromDocuments(docs)
	ragMessages = agentcontext.BuildMessages(messages, agentcontext.BuildOptions{
		Evidence: evidence,
		WorkingState: agentcontext.WorkingState{
			Conclusions: []string{fmt.Sprintf("Retrieved %d just-in-time evidence items for the current question.", len(evidence))},
		},
	})

	stream, err := o.llm.Stream(ctx, ragMessages)
	if err != nil {
		return "", fmt.Errorf("ali rag stream failed: %v", err)
	}
	defer stream.Close()

	var fullResp strings.Builder

	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("ali rag stream recv failed: %v", err)
		}
		if len(msg.Content) > 0 {
			fullResp.WriteString(msg.Content)
			cb(msg.Content)
		}
	}

	return fullResp.String(), nil
}

// streamWithoutRAG 当没有 RAG 文档时的流式响应
func (o *AliRAGModel) streamWithoutRAG(ctx context.Context, messages []*schema.Message, cb StreamCallback) (string, error) {
	log.Printf("Using AliRAGModel model for streamWithoutRAG")
	stream, err := o.llm.Stream(ctx, messages)
	if err != nil {
		return "", fmt.Errorf("ali rag stream failed: %v", err)
	}
	defer stream.Close()

	var fullResp strings.Builder

	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("ali rag stream recv failed: %v", err)
		}
		if len(msg.Content) > 0 {
			fullResp.WriteString(msg.Content)
			cb(msg.Content)
		}
	}

	return fullResp.String(), nil
}

func (o *AliRAGModel) GetModelType() string { return "2" }

// =================== MCP 实现 ===================

// MCPModel MCP模型实现，集成MCP服务
type MCPModel struct {
	llm        model.ToolCallingChatModel
	mcpClient  *client.Client
	username   string
	mcpBaseURL string
}

// NewMCPModel 创建MCP模型实例
func NewMCPModel(ctx context.Context, username string) (*MCPModel, error) {
	conf := config.GetConfig()
	key := conf.OpenAIConfig.OpenAIApiKey
	modelName := conf.RagModelConfig.RagChatModelName
	baseURL := conf.RagModelConfig.RagBaseUrl

	// 创建LLM
	llm, err := openai.NewChatModel(ctx, &openai.ChatModelConfig{
		BaseURL: baseURL,
		Model:   modelName,
		APIKey:  key,
	})
	if err != nil {
		return nil, fmt.Errorf("create mcp model failed: %v", err)
	}

	mcpBaseURL := "http://localhost:8081/mcp"

	return &MCPModel{
		llm:        llm,
		mcpBaseURL: mcpBaseURL,
		username:   username,
	}, nil
}

// getMCPClient 获取或创建MCP客户端
// 懒初始化，第一次调用 getMCPClient 时才创建 client，以后复用同一个 client。
func (m *MCPModel) getMCPClient(ctx context.Context) (*client.Client, error) {
	if m.mcpClient == nil {
		// 创建MCP客户端
		httpTransport, err := transport.NewStreamableHTTP(m.mcpBaseURL) //创建一个 HTTP 通信通道， MCP Client  ←HTTP→  MCP Server
		if err != nil {
			return nil, fmt.Errorf("create mcp transport failed: %v", err)
		}

		m.mcpClient = client.NewClient(httpTransport)

		// 初始化MCP客户端
		initRequest := mcp.InitializeRequest{}
		initRequest.Params.ProtocolVersion = mcp.LATEST_PROTOCOL_VERSION //客户端使用的 MCP 协议版本
		// 告诉MCP，我是哪个客户端，版本是多少
		initRequest.Params.ClientInfo = mcp.Implementation{
			Name:    "MCP-Go AIHelper Client",
			Version: "1.0.0",
		}
		initRequest.Params.Capabilities = mcp.ClientCapabilities{} //客户端能力声明

		// Client → Server 发送 initialize 请求，Server → Client 返回能力信息
		// 本质是 MCP handshake（握手）
		if _, err := m.mcpClient.Initialize(ctx, initRequest); err != nil {
			return nil, fmt.Errorf("mcp client initialize failed: %v", err)
		}
	}
	return m.mcpClient, nil
}

// GenerateResponse 生成响应，集成MCP工具
func (m *MCPModel) GenerateResponse(ctx context.Context, messages []*schema.Message) (*schema.Message, error) {
	log.Printf("Using MCPModel model for GenerateResponse")
	if len(messages) == 0 {
		return nil, fmt.Errorf("no messages provided")
	}

	// 获取最后一条消息
	lastMessage := messages[len(messages)-1]
	query := lastMessage.Content

	// 第一次调用AI：告诉AI使用固定的JSON格式
	firstPrompt := m.buildFirstPrompt(query)
	firstMessages := make([]*schema.Message, len(messages))
	copy(firstMessages, messages)
	firstMessages[len(firstMessages)-1] = &schema.Message{
		Role:    schema.User,
		Content: firstPrompt,
	}

	// 调用LLM生成第一次响应
	firstResp, err := m.llm.Generate(ctx, agentcontext.BuildMessages(firstMessages, agentcontext.BuildOptions{
		WorkingState: agentcontext.WorkingState{
			Conclusions: []string{"Decide whether the current question needs an MCP tool before answering."},
		},
	}))
	if err != nil {
		return nil, fmt.Errorf("mcp first generate failed: %v", err)
	}
	log.Println("first resp is ", firstResp)
	// 解析AI响应
	aiResult := firstResp.Content
	toolCall, err := m.parseAIResponse(aiResult)
	if err != nil {
		log.Printf("Failed to parse AI response: %v", err)
		return firstResp, nil
	}

	// 情况1：AI不调用工具，直接返回响应
	if !toolCall.IsToolCall {
		log.Println("toolCall IsToolCall is false ", firstResp)
		return firstResp, nil
	}
	log.Println("toolCall IsToolCall is true ", firstResp)
	// 情况2：AI要调用工具
	// 获取MCP客户端
	mcpClient, err := m.getMCPClient(ctx)
	if err != nil {
		log.Printf("MCP client error: %v", err)
		return firstResp, nil
	}

	// 调用MCP工具
	toolResult, err := m.callMCPTool(ctx, mcpClient, toolCall.ToolName, toolCall.Args)
	if err != nil {
		log.Printf("MCP tool call failed: %v", err)
		return firstResp, nil
	}

	// 第二次调用AI：将工具结果告诉AI
	secondPrompt := m.buildSecondPrompt(query, toolCall.ToolName, toolCall.Args, toolResult)
	secondMessages := make([]*schema.Message, len(messages))
	copy(secondMessages, messages)
	secondMessages[len(secondMessages)-1] = &schema.Message{
		Role:    schema.User,
		Content: secondPrompt,
	}

	// 调用LLM生成最终响应
	finalResp, err := m.llm.Generate(ctx, agentcontext.BuildMessages(secondMessages, agentcontext.BuildOptions{
		Evidence: []agentcontext.Evidence{agentcontext.ToolEvidence(toolCall.ToolName, toolCall.Args, toolResult)},
		WorkingState: agentcontext.WorkingState{
			Conclusions: []string{"An MCP tool was called just in time; use the tool result as dynamic evidence."},
		},
	}))

	if err != nil {
		return nil, fmt.Errorf("mcp second generate failed: %v", err)
	}
	log.Println("最终响应为：", finalResp)
	return finalResp, nil
}

// StreamResponse 流式响应，集成MCP工具
func (m *MCPModel) StreamResponse(ctx context.Context, messages []*schema.Message, cb StreamCallback) (string, error) {
	log.Printf("Using MCPModel model for StreamResponse")
	if len(messages) == 0 {
		return "", fmt.Errorf("no messages provided")
	}

	// 获取最后一条消息
	lastMessage := messages[len(messages)-1]
	query := lastMessage.Content

	// 第一次调用AI：告诉AI使用固定的JSON格式
	firstPrompt := m.buildFirstPrompt(query)
	firstMessages := make([]*schema.Message, len(messages))
	copy(firstMessages, messages)
	firstMessages[len(firstMessages)-1] = &schema.Message{
		Role:    schema.User,
		Content: firstPrompt,
	}

	// 第一次调用使用同步接口（非流式）
	firstResp, err := m.llm.Generate(ctx, agentcontext.BuildMessages(firstMessages, agentcontext.BuildOptions{
		WorkingState: agentcontext.WorkingState{
			Conclusions: []string{"Decide whether the current question needs an MCP tool before answering."},
		},
	}))
	if err != nil {
		return "", fmt.Errorf("mcp first generate failed: %v", err)
	}

	aiResult := firstResp.Content
	toolCall, err := m.parseAIResponse(aiResult)
	if err != nil {
		log.Printf("Failed to parse AI response: %v", err)
		return aiResult, nil
	}

	// 情况1：AI不调用工具，直接返回响应
	if !toolCall.IsToolCall {
		return aiResult, nil
	}

	// 情况2：AI要调用工具
	// 获取MCP客户端
	mcpClient, err := m.getMCPClient(ctx)
	if err != nil {
		log.Printf("MCP client error: %v", err)
		return aiResult, nil
	}

	// 调用MCP工具
	toolResult, err := m.callMCPTool(ctx, mcpClient, toolCall.ToolName, toolCall.Args)
	if err != nil {
		log.Printf("MCP tool call failed: %v", err)
		return aiResult, nil
	}

	// 第二次调用AI：将工具结果告诉AI，使用流式接口
	secondPrompt := m.buildSecondPrompt(query, toolCall.ToolName, toolCall.Args, toolResult)
	secondMessages := make([]*schema.Message, len(messages))
	copy(secondMessages, messages)
	secondMessages[len(secondMessages)-1] = &schema.Message{
		Role:    schema.User,
		Content: secondPrompt,
	}

	// 调用LLM生成最终响应（流式）
	stream, err := m.llm.Stream(ctx, agentcontext.BuildMessages(secondMessages, agentcontext.BuildOptions{
		Evidence: []agentcontext.Evidence{agentcontext.ToolEvidence(toolCall.ToolName, toolCall.Args, toolResult)},
		WorkingState: agentcontext.WorkingState{
			Conclusions: []string{"An MCP tool was called just in time; use the tool result as dynamic evidence."},
		},
	}))
	if err != nil {
		return "", fmt.Errorf("mcp second stream failed: %v", err)
	}
	defer stream.Close()

	var finalResp strings.Builder

	for {
		msg, err := stream.Recv()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", fmt.Errorf("mcp second stream recv failed: %v", err)
		}
		if len(msg.Content) > 0 {
			finalResp.WriteString(msg.Content)
			cb(msg.Content)
		}
	}

	return finalResp.String(), nil
}

// AIToolCall 表示AI工具调用请求
type AIToolCall struct {
	IsToolCall bool                   `json:"isToolCall"`
	ToolName   string                 `json:"toolName"`
	Args       map[string]interface{} `json:"args"`
}

// buildFirstPrompt 构建第一次调用的提示词
func (m *MCPModel) buildFirstPrompt(query string) string {
	return fmt.Sprintf(`你是一个智能助手，可以调用MCP工具来获取信息。

可用工具:
- get_weather: 获取指定城市的天气信息，参数: city（城市名称，支持中文和英文，如北京、Shanghai等）

严格规则（必须遵守）:

如果用户问题涉及天气查询：
你必须调用工具，并且只返回JSON，不允许返回任何解释文字，也不允许回复“建议用户去查询天气”这类话术。

正确格式示例：

{
  "isToolCall": true,
  "toolName": "get_weather",
  "args": {"city": "北京"}
}

如果不需要调用工具：
直接返回自然语言回答。

用户问题: %s

请根据需要调用适当的工具，然后给出综合的回答。`, query)
}

// buildSecondPrompt 构建第二次调用的提示词
func (m *MCPModel) buildSecondPrompt(query, toolName string, args map[string]interface{}, toolResult string) string {
	return fmt.Sprintf(`你是一个智能助手，可以调用MCP工具来获取信息。

工具执行结果:
工具名称: %s
工具参数: %v
工具结果: %s

用户问题: %s

请根据工具结果和用户问题，给出最终的综合回答。`, toolName, args, toolResult, query)
}

// parseAIResponse 解析AI响应，检查是否包含工具调用
func (m *MCPModel) parseAIResponse(response string) (*AIToolCall, error) {
	cleaned := strings.TrimSpace(response)

	// 1) 先尝试直接按 JSON 解析
	var toolCall AIToolCall
	if err := json.Unmarshal([]byte(cleaned), &toolCall); err == nil {
		if toolCall.IsToolCall && toolCall.ToolName != "" {
			return &toolCall, nil
		}
		return &AIToolCall{IsToolCall: false}, nil
	}

	// 2) 尝试从 markdown code fence 中提取 JSON
	if jsonBlock := extractJSONBlock(cleaned); jsonBlock != "" {
		if err := json.Unmarshal([]byte(jsonBlock), &toolCall); err == nil && toolCall.IsToolCall && toolCall.ToolName != "" {
			return &toolCall, nil
		}
	}

	// 3) 如果模型没有严格输出 JSON，但出现了天气意图，则降级推断为工具调用
	city := m.extractCityFromResponse(cleaned)
	if city != "" && (strings.Contains(cleaned, "get_weather") || strings.Contains(cleaned, "天气") || strings.Contains(strings.ToLower(cleaned), "weather")) {
		return &AIToolCall{
			IsToolCall: true,
			ToolName:   "get_weather",
			Args:       map[string]interface{}{"city": city},
		}, nil
	}

	// 不是工具调用
	return &AIToolCall{IsToolCall: false}, nil
}

func extractJSONBlock(s string) string {
	re := regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")
	matches := re.FindStringSubmatch(s)
	if len(matches) >= 2 {
		return strings.TrimSpace(matches[1])
	}
	return ""
}

func pickFirstGroup(re *regexp.Regexp, s string) string {
	matches := re.FindStringSubmatch(s)
	if len(matches) >= 2 {
		return strings.TrimSpace(matches[1])
	}
	return ""
}

// extractCityFromResponse 从响应中提取城市名称
func (m *MCPModel) extractCityFromResponse(response string) string {
	// 1) 尝试直接从 JSON 提取
	var toolCall AIToolCall
	if err := json.Unmarshal([]byte(response), &toolCall); err == nil {
		if args, ok := toolCall.Args["city"].(string); ok && strings.TrimSpace(args) != "" {
			return strings.TrimSpace(args)
		}
	}

	// 2) 尝试从 code fence JSON 提取
	if jsonBlock := extractJSONBlock(response); jsonBlock != "" {
		if err := json.Unmarshal([]byte(jsonBlock), &toolCall); err == nil {
			if args, ok := toolCall.Args["city"].(string); ok && strings.TrimSpace(args) != "" {
				return strings.TrimSpace(args)
			}
		}
	}

	// 3) 正则兜底：支持 city 字段、中文“城市:xxx”、以及“xxx天气”
	if city := pickFirstGroup(regexp.MustCompile(`"city"\s*:\s*"([^"]+)"`), response); city != "" {
		return city
	}
	if city := pickFirstGroup(regexp.MustCompile(`(?:城市|city)\s*[：:]\s*([\p{Han}A-Za-z\s]+)`), response); city != "" {
		return city
	}
	if city := pickFirstGroup(regexp.MustCompile(`([\p{Han}A-Za-z]+)\s*天气`), response); city != "" {
		return city
	}

	return ""
}

// callMCPTool 调用MCP工具
func (m *MCPModel) callMCPTool(ctx context.Context, client *client.Client, toolName string, args map[string]interface{}) (string, error) {
	callToolRequest := mcp.CallToolRequest{
		Params: mcp.CallToolParams{
			Name:      toolName,
			Arguments: args,
		},
	}

	result, err := client.CallTool(ctx, callToolRequest)
	if err != nil {
		return "", fmt.Errorf("mcp tool call failed: %v", err)
	}

	// 提取工具结果文本
	var text string
	// result.Content是一个内容数组，里面可能包含文本/图片/文件/JSON
	for _, content := range result.Content {
		if textContent, ok := content.(mcp.TextContent); ok {
			text += textContent.Text + "\n"
		}
	}

	return text, nil
}

// GetModelType 获取模型类型
func (m *MCPModel) GetModelType() string { return "3" }

// Close 关闭MCP客户端
func (m *MCPModel) Close() {
	if m.mcpClient != nil {
		m.mcpClient.Close()
	}
}
