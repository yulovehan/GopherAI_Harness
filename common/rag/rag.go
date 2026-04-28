package rag

import (
	"GopherAI/common/qdrant"
	"GopherAI/config"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	embeddingArk "github.com/cloudwego/eino-ext/components/embedding/ark"
	"github.com/cloudwego/eino/components/embedding"
	"github.com/cloudwego/eino/schema"
)

type SearchResult = qdrant.SearchResult

var RRFMerge = qdrant.RRFMerge

// 把文档变成向量，并存进 Redis
type RAGIndexer struct {
	embedding  embedding.Embedder
	client     *qdrant.Client
	collection string
}

// 把问题转成向量，并查找最相关文档
type RAGQuery struct {
	embedding  embedding.Embedder
	client     *qdrant.Client
	collection string
	topK       int
}

// 构建知识库索引
// 专业说法：文本解析、文本切块、向量化、存储向量
// 通俗理解：把“人能读的文档”，转换成“AI 能按语义搜索的格式”，并存起来
func NewRAGIndexer(filename, embeddingModel string) (*RAGIndexer, error) {

	// 用于控制整个初始化流程（超时 / 取消等），这里先用默认背景即可
	ctx := context.Background()

	// 从环境变量中读取调用向量模型所需的 API Key
	apiKey := config.GetConfig().OpenAIConfig.OpenAIApiKey

	// 向量的维度大小（等于向量模型输出的数字个数）
	// Redis 在创建向量索引时必须提前知道这个值
	dimension := config.GetConfig().RagModelConfig.RagDimension

	// 1. 配置并创建“向量生成器”（Embedding）
	// 可以理解为：找一个“翻译官”，
	// 专门负责把文本翻译成 AI 能理解的“向量表示”
	embedConfig := &embeddingArk.EmbeddingConfig{
		BaseURL: config.GetConfig().RagModelConfig.RagBaseUrl, // 向量模型服务地址
		APIKey:  apiKey,                                       // 鉴权信息
		Model:   embeddingModel,                               // 使用哪个向量模型
	}

	// 创建向量生成器实例
	// 后续所有文本的“向量化”都会通过它完成
	embedder, err := embeddingArk.NewEmbedder(ctx, embedConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create embedder: %w", err)
	}

	qdrantClient := qdrant.NewClient(config.GetConfig().QdrantConfig.Host, config.GetConfig().QdrantConfig.Port)
	collectionName := buildCollectionName(config.GetConfig().QdrantConfig.Collection, filename)
	if err := qdrantClient.CreateCollection(ctx, collectionName, dimension); err != nil {
		return nil, fmt.Errorf("failed to init qdrant collection %s: %w (ensure Qdrant is running)", collectionName, err)
	}

	return &RAGIndexer{
		embedding:  embedder,
		client:     qdrantClient,
		collection: collectionName,
	}, nil
}

// IndexFile 读取文件内容并创建向量索引
func (r *RAGIndexer) IndexFile(ctx context.Context, filePath string) error {
	// 读取文件内容
	content, err := os.ReadFile(filePath)
	if err != nil {
		return fmt.Errorf("failed to read file: %w", err)
	}

	// 数据清洗和预处理
	cleanedText := preprocessText(string(content))
	if cleanedText == "" {
		return fmt.Errorf("file content is empty after preprocessing")
	}

	const (
		maxChunkRunes = 800
		overlapRunes  = 120
	)
	chunks := splitTextRecursively(cleanedText, maxChunkRunes, overlapRunes)
	if len(chunks) == 0 {
		return fmt.Errorf("no chunks generated for file: %s", filePath)
	}

	docs := make([]*schema.Document, 0, len(chunks))
	for i, chunk := range chunks {
		docs = append(docs, &schema.Document{
			ID:      fmt.Sprintf("doc_%d", i+1),
			Content: chunk,
			MetaData: map[string]any{
				"source":      filePath,
				"chunk_index": i,
				"chunk_total": len(chunks),
			},
		})
	}

	texts := make([]string, 0, len(docs))
	for _, doc := range docs {
		texts = append(texts, doc.Content)
	}

	vectors, err := r.embedding.EmbedStrings(ctx, texts)
	if err != nil {
		return fmt.Errorf("failed to embed chunks: %w", err)
	}

	points := make([]qdrant.Point, 0, len(docs))
	for i, doc := range docs {
		points = append(points, qdrant.Point{
			ID:     uint64(i + 1),
			Vector: toFloat32Slice(vectors[i]),
			Payload: map[string]any{
				"doc_id":      doc.ID,
				"content":     doc.Content,
				"source":      doc.MetaData["source"],
				"chunk_index": doc.MetaData["chunk_index"],
				"chunk_total": doc.MetaData["chunk_total"],
			},
		})
	}

	if err := r.client.UpsertPoints(ctx, r.collection, points); err != nil {
		return fmt.Errorf("failed to upsert points into collection %s: %w", r.collection, err)
	}
	log.Printf("[RAG] ✅ Indexed %d points into collection %s (file=%s)", len(points), r.collection, filePath)

	return nil
}

func preprocessText(text string) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")

	lines := strings.Split(text, "\n")
	cleanedLines := make([]string, 0, len(lines))
	emptyCount := 0
	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			emptyCount++
			// 连续空行最多保留一个，避免噪音
			if emptyCount > 1 {
				continue
			}
			cleanedLines = append(cleanedLines, "")
			continue
		}
		emptyCount = 0
		cleanedLines = append(cleanedLines, trimmed)
	}
	return strings.TrimSpace(strings.Join(cleanedLines, "\n"))
}

func splitTextRecursively(text string, maxChunkRunes, overlapRunes int) []string {
	paragraphs := splitByParagraph(text)
	baseChunks := make([]string, 0)

	for _, p := range paragraphs {
		if p == "" {
			continue
		}
		if utf8.RuneCountInString(p) <= maxChunkRunes {
			baseChunks = append(baseChunks, p)
			continue
		}

		// 段落过长 -> 句子级切分
		sentences := splitBySentence(p)
		baseChunks = append(baseChunks, packUnits(sentences, maxChunkRunes)...)
	}

	return applyOverlap(baseChunks, overlapRunes)
}

func splitByParagraph(text string) []string {
	parts := strings.Split(text, "\n\n")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}

func splitBySentence(paragraph string) []string {
	var sentences []string
	var current strings.Builder

	for _, r := range paragraph {
		current.WriteRune(r)
		if isSentenceBoundary(r) {
			s := strings.TrimSpace(current.String())
			if s != "" {
				sentences = append(sentences, s)
			}
			current.Reset()
		}
	}

	if current.Len() > 0 {
		s := strings.TrimSpace(current.String())
		if s != "" {
			sentences = append(sentences, s)
		}
	}
	return sentences
}

func isSentenceBoundary(r rune) bool {
	switch r {
	case '。', '！', '？', '；', '.', '!', '?', ';':
		return true
	default:
		return false
	}
}

func packUnits(units []string, maxChunkRunes int) []string {
	chunks := make([]string, 0)
	var current strings.Builder
	currentRunes := 0

	flushCurrent := func() {
		if currentRunes == 0 {
			return
		}
		chunks = append(chunks, strings.TrimSpace(current.String()))
		current.Reset()
		currentRunes = 0
	}

	for _, unit := range units {
		unit = strings.TrimSpace(unit)
		if unit == "" {
			continue
		}
		unitRunes := utf8.RuneCountInString(unit)

		// 句子过长 -> 字符级切分（递归的最后兜底）
		if unitRunes > maxChunkRunes {
			flushCurrent()
			chunks = append(chunks, splitByChars(unit, maxChunkRunes)...)
			continue
		}

		separatorRunes := 0
		separator := ""
		if currentRunes > 0 {
			separator = " "
			separatorRunes = 1
		}

		if currentRunes+separatorRunes+unitRunes <= maxChunkRunes {
			if separator != "" {
				current.WriteString(separator)
			}
			current.WriteString(unit)
			currentRunes += separatorRunes + unitRunes
		} else {
			flushCurrent()
			current.WriteString(unit)
			currentRunes = unitRunes
		}
	}

	flushCurrent()
	return chunks
}

func splitByChars(text string, maxChunkRunes int) []string {
	runes := []rune(text)
	out := make([]string, 0)
	for start := 0; start < len(runes); start += maxChunkRunes {
		end := start + maxChunkRunes
		if end > len(runes) {
			end = len(runes)
		}
		chunk := strings.TrimSpace(string(runes[start:end]))
		if chunk != "" {
			out = append(out, chunk)
		}
	}
	return out
}

func applyOverlap(chunks []string, overlapRunes int) []string {
	if len(chunks) == 0 || overlapRunes <= 0 {
		return chunks
	}

	out := make([]string, 0, len(chunks))
	for i, chunk := range chunks {
		chunk = strings.TrimSpace(chunk)
		if chunk == "" {
			continue
		}
		if i == 0 {
			out = append(out, chunk)
			continue
		}
		prefix := tailRunes(chunks[i-1], overlapRunes)
		if prefix != "" {
			out = append(out, strings.TrimSpace(prefix+"\n"+chunk))
		} else {
			out = append(out, chunk)
		}
	}
	return out
}

func tailRunes(s string, n int) string {
	if n <= 0 || s == "" {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= n {
		return strings.TrimSpace(s)
	}
	return strings.TrimSpace(string(runes[len(runes)-n:]))
}

// DeleteIndex 删除指定文件的知识库索引（静态方法，不依赖实例）
func toFloat32Slice(values []float64) []float32 {
	out := make([]float32, len(values))
	for i, v := range values {
		out[i] = float32(v)
	}
	return out
}

func DeleteIndex(ctx context.Context, filename string) error {
	cfg := config.GetConfig().QdrantConfig
	client := qdrant.NewClient(cfg.Host, cfg.Port)
	collection := buildCollectionName(cfg.Collection, filename)
	if err := client.DeleteCollection(ctx, collection); err != nil {
		return fmt.Errorf("failed to delete qdrant collection: %w", err)
	}
	return nil
}

// NewRAGQuery 创建 RAG 查询器（用于向量检索和问答）
func NewRAGQuery(ctx context.Context, username string) (*RAGQuery, error) {
	cfg := config.GetConfig()
	apiKey := config.GetConfig().OpenAIConfig.OpenAIApiKey

	// 创建 embedding 模型
	embedConfig := &embeddingArk.EmbeddingConfig{
		BaseURL: cfg.RagModelConfig.RagBaseUrl,
		APIKey:  apiKey,
		Model:   cfg.RagModelConfig.RagEmbeddingModel,
	}
	embedder, err := embeddingArk.NewEmbedder(ctx, embedConfig)
	if err != nil {
		return nil, fmt.Errorf("failed to create embedder: %w", err)
	}

	// 获取用户上传的文件名（假设每个用户只有一个文件）
	// 这里需要从用户目录读取文件名
	userDir := fmt.Sprintf("uploads/%s", username)
	files, err := os.ReadDir(userDir)
	if err != nil || len(files) == 0 {
		return nil, fmt.Errorf("no uploaded file found for user %s", username)
	}

	var filename string
	for _, f := range files {
		// f.IsDir()判断一个文件是否是目录（文件夹）的方法,这里只读了一个文件
		// TODO：根据用户上传的文件名，读取文件内容，并创建向量索引
		if !f.IsDir() {
			filename = f.Name()
			break
		}
	}

	if filename == "" {
		return nil, fmt.Errorf("no valid file found for user %s", username)
	}

	qcfg := cfg.QdrantConfig

	return &RAGQuery{
		embedding:  embedder,
		client:     qdrant.NewClient(qcfg.Host, qcfg.Port),
		collection: buildCollectionName(qcfg.Collection, filename),
		topK:       qcfg.TopK,
	}, nil
}

// RetrieveDocuments 检索相关文档
func (r *RAGQuery) RetrieveDocuments(ctx context.Context, query string) ([]*schema.Document, error) {
	// 生成查询向量
	embeddings, err := r.embedding.EmbedStrings(ctx, []string{query})
	if err != nil {
		// 降级：纯 BM25
		if config.GetConfig().QdrantConfig.BM25Enabled {
			log.Printf("Embedding failed, falling back to BM25 only: %v", err)
			bm25Results, _ := r.client.SearchBM25(ctx, r.collection, query, r.topK)
			return convertResultsToDocs(bm25Results), nil
		}
		return nil, fmt.Errorf("failed to embed query: %w", err)
	}
	if len(embeddings) == 0 {
		return nil, fmt.Errorf("empty query embedding")
	}

	// 向量检索
	denseResults, err := r.client.SearchDense(ctx, r.collection, toFloat32Slice(embeddings[0]), r.topK*2)
	if err != nil {
		log.Printf("Dense search failed: %v", err)
		denseResults = []SearchResult{}
	}

	// BM25 检索（如果启用）
	var bm25Results []SearchResult
	if config.GetConfig().QdrantConfig.BM25Enabled {
		bm25Results, err = r.client.SearchBM25(ctx, r.collection, query, r.topK*2)
		if err != nil {
			log.Printf("BM25 search failed, skipping: %v", err)
			bm25Results = []SearchResult{}
		}
	}

	// RRF 融合（如果启用且有 BM25 结果）
	mergedResults := denseResults
	if config.GetConfig().QdrantConfig.BM25Enabled && len(bm25Results) > 0 && len(denseResults) > 0 {
		mergedResults = RRFMerge(denseResults, bm25Results, r.topK*3)
	} else if len(bm25Results) > 0 {
		mergedResults = bm25Results
	}

	// 如果没有结果
	if len(mergedResults) == 0 {
		return []*schema.Document{}, nil
	}

	// Rerank 重排（如果启用）
	if config.GetConfig().RagModelConfig.RagRerankEnabled {
		rerankedDocs, err := r.rerankDocuments(ctx, query, mergedResults)
		if err != nil {
			log.Printf("Rerank failed, using merged results: %v", err)
		} else {
			mergedResults = rerankedDocs
		}
	}

	// 转换为文档
	docs := convertResultsToDocs(mergedResults)
	return docs[:min(len(docs), r.topK)], nil
}

// rerankDocuments 使用 Volcengine Ark Rerank API 对文档重排
func (r *RAGQuery) rerankDocuments(ctx context.Context, query string, results []SearchResult) ([]SearchResult, error) {
	// 提取候选文档内容
	candidates := make([]string, 0, len(results))
	idToResult := make(map[int]SearchResult)
	for i, res := range results {
		if content, ok := res.Payload["content"].(string); ok && content != "" {
			candidates = append(candidates, content)
			idToResult[i] = res
		}
	}

	if len(candidates) == 0 {
		return results, nil
	}

	// 构造 Rerank 请求
	model := config.GetConfig().RagModelConfig.RagRerankModel
	apiKey := config.GetConfig().OpenAIConfig.OpenAIApiKey

	requestBody := map[string]interface{}{
		"model":     model,
		"query":     query,
		"documents": candidates,
	}

	reqBody, err := json.Marshal(requestBody)
	if err != nil {
		return results, fmt.Errorf("failed to marshal rerank request: %w", err)
	}

	// 发送 HTTP 请求
	baseURL := config.GetConfig().RagModelConfig.RagBaseUrl
	if !strings.HasSuffix(baseURL, "/") {
		baseURL += "/"
	}
	url := baseURL + "rerank"

	req, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewBuffer(reqBody))
	if err != nil {
		return results, fmt.Errorf("failed to create rerank request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+apiKey)

	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return results, fmt.Errorf("rerank API call failed: %w", err)
	}
	defer resp.Body.Close()

	// 读取响应
	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return results, fmt.Errorf("failed to read rerank response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		log.Printf("Rerank API returned status %d: %s", resp.StatusCode, string(respBody))
		return results, fmt.Errorf("rerank API returned status %d", resp.StatusCode)
	}

	// 解析响应
	type RerankResult struct {
		Index int     `json:"index"`
		Score float64 `json:"relevance_score"`
	}
	var rerankResp struct {
		Results []RerankResult `json:"results"`
	}

	if err := json.Unmarshal(respBody, &rerankResp); err != nil {
		log.Printf("Failed to parse rerank response: %v, body: %s", err, string(respBody))
		return results, fmt.Errorf("failed to parse rerank response: %w", err)
	}

	// 按 rerank 分数排序
	type rankedItem struct {
		Result SearchResult
		Score  float64
	}
	rankedItems := make([]rankedItem, 0, len(rerankResp.Results))
	for _, rr := range rerankResp.Results {
		if rr.Index >= 0 && rr.Index < len(candidates) {
			rankedItems = append(rankedItems, rankedItem{
				Result: idToResult[rr.Index],
				Score:  rr.Score,
			})
		}
	}

	// 降序排序
	sort.Slice(rankedItems, func(i, j int) bool {
		return rankedItems[i].Score > rankedItems[j].Score
	})

	// 提取排序后的结果
	reranked := make([]SearchResult, len(rankedItems))
	for i, item := range rankedItems {
		reranked[i] = item.Result
	}

	return reranked, nil
}

// convertResultsToDocs 转换搜索结果为文档
func convertResultsToDocs(results []SearchResult) []*schema.Document {
	docs := make([]*schema.Document, 0, len(results))
	for _, item := range results {
		doc := &schema.Document{
			ID:       fmt.Sprintf("%v", item.ID),
			Content:  "",
			MetaData: map[string]any{"score": item.Score},
		}
		if content, ok := item.Payload["content"].(string); ok {
			doc.Content = content
		}
		if source, ok := item.Payload["source"]; ok {
			doc.MetaData["source"] = source
		}
		if chunkIndex, ok := item.Payload["chunk_index"]; ok {
			doc.MetaData["chunk_index"] = chunkIndex
		}
		if chunkTotal, ok := item.Payload["chunk_total"]; ok {
			doc.MetaData["chunk_total"] = chunkTotal
		}
		docs = append(docs, doc)
	}
	return docs
}

// min 返回较小值
func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func buildCollectionName(prefix, filename string) string {
	safe := strings.ToLower(filename)
	replacer := strings.NewReplacer(".", "_", "-", "_", "/", "_", "\\", "_", " ", "_")
	safe = replacer.Replace(safe)
	return fmt.Sprintf("%s_%s", prefix, safe)
}

// BuildRAGPrompt 构建包含检索文档的提示词
func BuildRAGPrompt(query string, docs []*schema.Document) string {
	if len(docs) == 0 {
		return query
	}

	contextText := ""
	for i, doc := range docs {
		contextText += fmt.Sprintf("[文档 %d]: %s\n\n", i+1, doc.Content)
	}

	prompt := fmt.Sprintf(`基于以下参考文档回答用户的问题。如果文档中没有相关信息，请说明无法找到相关信息。

参考文档：
%s

用户问题：%s

请提供准确、完整的回答：`, contextText, query)

	return prompt
}
