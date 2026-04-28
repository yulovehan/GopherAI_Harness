package qdrant

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

type Client struct {
	baseURL    string
	httpClient *http.Client
}

type Point struct {
	ID      uint64         `json:"id"`
	Vector  []float32      `json:"vector"`
	Payload map[string]any `json:"payload"`
}

// RRFMerge 使用 Reciprocal Rank Fusion 合并两个检索结果
func RRFMerge(vectorResults, bm25Results []SearchResult, topK int) []SearchResult {
	const k = 60
	scores := make(map[any]float64)
	ids := make(map[any]int)

	// 向量检索结果评分
	for rank, res := range vectorResults {
		scores[res.ID] += 1.0 / float64(k+rank+1)
		ids[res.ID] = rank
	}

	// BM25 结果评分
	for rank, res := range bm25Results {
		scores[res.ID] += 1.0 / float64(k+rank+1)
		if _, exists := ids[res.ID]; !exists {
			ids[res.ID] = len(ids)
		}
	}

	// 合并并排序
	type scoreItem struct {
		ID    any
		Score float64
	}
	scoreList := make([]scoreItem, 0, len(scores))
	for id, score := range scores {
		scoreList = append(scoreList, scoreItem{ID: id, Score: score})
	}

	// 降序排序
	sort.Slice(scoreList, func(i, j int) bool {
		return scoreList[i].Score > scoreList[j].Score
	})

	// 构建结果（去重）
	seen := make(map[any]bool)
	merged := make([]SearchResult, 0, topK)
	for _, item := range scoreList {
		if seen[item.ID] {
			continue
		}
		seen[item.ID] = true
		merged = append(merged, SearchResult{
			ID:    item.ID,
			Score: item.Score,
		})
		if len(merged) >= topK {
			break
		}
	}

	// 填充 payload
	for i := range merged {
		for _, res := range vectorResults {
			if merged[i].ID == res.ID {
				merged[i].Payload = res.Payload
				break
			}
		}
		if merged[i].Payload == nil {
			for _, res := range bm25Results {
				if merged[i].ID == res.ID {
					merged[i].Payload = res.Payload
					break
				}
			}
		}
	}

	return merged
}

type SearchResult struct {
	ID      any            `json:"id"`
	Score   float64        `json:"score"`
	Payload map[string]any `json:"payload"`
}

func NewClient(host string, port int) *Client {
	return &Client{
		baseURL:    fmt.Sprintf("http://%s:%d", host, port),
		httpClient: &http.Client{Timeout: 2 * time.Minute}, // increased timeout to handle slow Qdrant startup
	}
}

func (c *Client) CreateCollection(ctx context.Context, collection string, dimension int) error {
	body := map[string]any{
		"vectors": map[string]any{
			"size":     dimension,
			"distance": "Cosine",
		},
	}

	respBody, status, err := c.request(ctx, http.MethodPut, fmt.Sprintf("/collections/%s", collection), body)
	if err != nil {
		return err
	}

	// Qdrant 重复创建集合会返回 409，这里当作可接受状态
	if status != http.StatusOK && status != http.StatusConflict {
		return fmt.Errorf("create collection failed: status=%d body=%s", status, string(respBody))
	}
	return nil
}

func (c *Client) DeleteCollection(ctx context.Context, collection string) error {
	respBody, status, err := c.request(ctx, http.MethodDelete, fmt.Sprintf("/collections/%s", collection), nil)
	if err != nil {
		return err
	}
	if status != http.StatusOK && status != http.StatusNotFound {
		return fmt.Errorf("delete collection failed: status=%d body=%s", status, string(respBody))
	}
	return nil
}

func (c *Client) UpsertPoints(ctx context.Context, collection string, points []Point) error {
	body := map[string]any{"points": points}

	respBody, status, err := c.request(ctx, http.MethodPut, fmt.Sprintf("/collections/%s/points?wait=true", collection), body)
	if err != nil {
		return err
	}
	if status != http.StatusOK {
		return fmt.Errorf("upsert points failed: status=%d body=%s", status, string(respBody))
	}
	return nil
}

func (c *Client) SearchDense(ctx context.Context, collection string, vector []float32, topK int) ([]SearchResult, error) {
	body := map[string]any{
		"vector":       vector,
		"limit":        topK,
		"with_payload": true,
	}
	respBody, status, err := c.request(ctx, http.MethodPost, fmt.Sprintf("/collections/%s/points/search", collection), body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("search failed: status=%d body=%s", status, string(respBody))
	}

	var resp struct {
		Result []SearchResult `json:"result"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("decode search response failed: %w", err)
	}
	return resp.Result, nil
}

// Search 暂时保留，别名到 SearchDense
func (c *Client) Search(ctx context.Context, collection string, vector []float32, topK int) ([]SearchResult, error) {
	return c.SearchDense(ctx, collection, vector, topK)
}

func (c *Client) SearchBM25(ctx context.Context, collection string, query string, topK int) ([]SearchResult, error) {
	body := map[string]any{
		"query":        query,
		"limit":        topK,
		"with_payload": true,
	}

	respBody, status, err := c.request(ctx, http.MethodPost, fmt.Sprintf("/collections/%s/points/query", collection), body)
	if err != nil {
		return nil, err
	}
	if status != http.StatusOK {
		// BM25 可能不支持，返回空结果而不是报错
		// log.Printf("BM25 search failed (maybe not supported): status=%d", status)
		return []SearchResult{}, nil
	}

	var resp struct {
		Points []struct {
			ID      any            `json:"id"`
			Score   float64        `json:"score"`
			Payload map[string]any `json:"payload"`
		} `json:"points"`
	}
	if err := json.Unmarshal(respBody, &resp); err != nil {
		return nil, fmt.Errorf("decode BM25 search response failed: %w", err)
	}

	results := make([]SearchResult, len(resp.Points))
	for i, p := range resp.Points {
		results[i] = SearchResult{
			ID:      p.ID,
			Score:   p.Score,
			Payload: p.Payload,
		}
	}
	return results, nil
}

func (c *Client) request(ctx context.Context, method, path string, body any) ([]byte, int, error) {
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, 0, fmt.Errorf("marshal body failed: %w", err)
		}
		reader = bytes.NewReader(raw)
	}

	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, reader)
	if err != nil {
		return nil, 0, fmt.Errorf("create request failed: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return nil, 0, fmt.Errorf("qdrant unreachable at %s (deadline exceeded): %w", c.baseURL, err)
		}
		if strings.Contains(err.Error(), "connect: connection refused") {
			return nil, 0, fmt.Errorf("qdrant connection refused at %s: %w", c.baseURL, err)
		}
		return nil, 0, fmt.Errorf("do request failed: %w", err)
	}
	defer resp.Body.Close()

	respBody, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, resp.StatusCode, fmt.Errorf("read response failed: %w", err)
	}
	return respBody, resp.StatusCode, nil
}
