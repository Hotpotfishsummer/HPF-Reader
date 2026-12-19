package httpapi

import (
	"net/http"
	"strconv"
	"strings"

	"github.com/hpf-reader/hpf-reader/apps/server/internal/idgen"
	"github.com/hpf-reader/hpf-reader/apps/server/internal/store"
)

// ---- DTO（与 api/openapi.yaml 的 CharacterGraph* schema 一一对应，字段名 camelCase）----

// characterGraphNodeDTO 对应 CharacterGraphNode。
// Aliases 契约里是可选数组：空时输出 [] 而不是 null（前端不用判空）。
type characterGraphNodeDTO struct {
	ID            string   `json:"id"`
	Canonical     string   `json:"canonical"`
	Kind          string   `json:"kind"`
	ChapterCount  int      `json:"chapterCount"`
	FirstChapter  int      `json:"firstChapter"`
	FirstProgress float64  `json:"firstProgress"`
	Aliases       []string `json:"aliases"`
}

// characterGraphEdgeDTO 对应 CharacterGraphEdge。
// RelLabel / Evidence 契约里是 nullable：空字符串输出为 null 更符合「共现边为空」的语义。
type characterGraphEdgeDTO struct {
	ID            string  `json:"id"`
	From          string  `json:"from"`
	To            string  `json:"to"`
	RelType       string  `json:"relType"`
	RelLabel      *string `json:"relLabel"`
	Confidence    float64 `json:"confidence"`
	FirstChapter  int     `json:"firstChapter"`
	FirstProgress float64 `json:"firstProgress"`
	Evidence      *string `json:"evidence"`
	Source        string  `json:"source"`
}

// characterGraphDTO 对应 CharacterGraph。
type characterGraphDTO struct {
	BookID      string                  `json:"bookId"`
	MaxChapter  int                     `json:"maxChapter"`
	MaxProgress *float64                `json:"maxProgress,omitempty"`
	Nodes       []characterGraphNodeDTO `json:"nodes"`
	Edges       []characterGraphEdgeDTO `json:"edges"`
}

// handleGetCharacterGraph 是 GET /v1/books/{bookId}/character-graph?maxChapter=N。
//
// 防剧透是本接口的核心语义（契约描述）：
// maxChapter 是读者当前读到的章节序号，服务端只返回 first_chapter <= maxChapter
// 的边，以及「在过滤后有边相连或有 mention」的节点。过滤在 store 层完成
// （GetCharacterGraph），HTTP 层只负责参数校验与 DTO 映射——
// 过滤逻辑放进 store 的理由：它是数据语义（「哪些边算已揭示」），不是传输语义。
//
// 空图谱返回 200 + {nodes:[],edges:[]}，不是 404：
// 尚未运行 entity_normalize 的书是合法状态，客户端据此引导用户先触发抽取任务
// （契约 description 明确写了这一点）。
func (s *Server) handleGetCharacterGraph(w http.ResponseWriter, r *http.Request) {
	claims, _ := claimsFrom(r.Context())

	bookID := r.PathValue("bookId")
	if !idgen.IsUUID(bookID) {
		writeError(w, http.StatusBadRequest, codeInvalidRequest, "bookId must be a UUID", nil)
		return
	}

	// 优先支持 maxProgress（0.0..1.0，全书阅读进度，与书籍目录结构彻底解耦）；
	// 若未传 maxProgress 则向后兼容 maxChapter；两者都缺时拒绝（缺省等于主动剧透）。
	rawProgress := strings.TrimSpace(r.URL.Query().Get("maxProgress"))
	rawMax := strings.TrimSpace(r.URL.Query().Get("maxChapter"))

	var (
		useProgress bool
		maxProgress float64
		maxChapter  int
	)
	if rawProgress != "" {
		v, err := strconv.ParseFloat(rawProgress, 64)
		if err != nil || v < 0 || v > 1 {
			writeError(w, http.StatusBadRequest, codeInvalidRequest,
				"maxProgress must be a number between 0 and 1", nil)
			return
		}
		useProgress = true
		maxProgress = v
	} else if rawMax != "" {
		v, err := strconv.Atoi(rawMax)
		if err != nil || v < 0 {
			writeError(w, http.StatusBadRequest, codeInvalidRequest,
				"maxChapter must be a non-negative integer", nil)
			return
		}
		maxChapter = v
	} else {
		writeError(w, http.StatusBadRequest, codeInvalidRequest,
			"maxProgress (0..1) or maxChapter (>=0) is required", nil)
		return
	}

	// 权限校验：书必须属于当前用户（GetBook 内部按 userID 过滤，不存在返回 ErrNotFound）。
	if _, err := s.store.GetBook(r.Context(), claims.UserID, bookID); err != nil {
		writeStoreError(w, err)
		return
	}

	var (
		graph store.CharacterGraph
		err   error
	)
	if useProgress {
		graph, err = s.store.GetCharacterGraphByProgress(r.Context(), bookID, maxProgress)
	} else {
		graph, err = s.store.GetCharacterGraph(r.Context(), bookID, maxChapter)
	}
	if err != nil {
		writeStoreError(w, err)
		return
	}
	var maxProgressPtr *float64
	if useProgress {
		p := maxProgress
		maxProgressPtr = &p
	}
	writeJSON(w, http.StatusOK, toCharacterGraphDTO(bookID, maxChapter, maxProgressPtr, graph))
}

// toCharacterGraphDTO 把 store 层结果映射成契约 DTO。
//
// 两个刻意处理：
//  1. Nodes/Edges 永远是非 nil 切片：契约要求空图谱输出 [] 而不是 null；
//  2. RelLabel/Evidence 空字符串转 nil：契约里它们是 nullable，
//     共现边没有文案与证据，输出 null 比 "" 更准确地表达「没有」。
func toCharacterGraphDTO(bookID string, maxChapter int, maxProgress *float64, g store.CharacterGraph) characterGraphDTO {
	nodes := make([]characterGraphNodeDTO, 0, len(g.Nodes))
	for _, n := range g.Nodes {
		aliases := n.Aliases
		if aliases == nil {
			aliases = []string{}
		}
		nodes = append(nodes, characterGraphNodeDTO{
			ID:            n.ID,
			Canonical:     n.Canonical,
			Kind:          n.Kind,
			ChapterCount:  n.ChapterCount,
			FirstChapter:  n.FirstChapter,
			FirstProgress: n.FirstProgress,
			Aliases:       aliases,
		})
	}
	edges := make([]characterGraphEdgeDTO, 0, len(g.Edges))
	for _, e := range g.Edges {
		var relLabel, evidence *string
		if e.RelLabel != "" {
			l := e.RelLabel
			relLabel = &l
		}
		if e.Evidence != "" {
			v := e.Evidence
			evidence = &v
		}
		edges = append(edges, characterGraphEdgeDTO{
			ID:            e.ID,
			From:          e.FromEntity,
			To:            e.ToEntity,
			RelType:       e.RelType,
			RelLabel:      relLabel,
			Confidence:    e.Confidence,
			FirstChapter:  e.FirstChapter,
			FirstProgress: e.FirstProgress,
			Evidence:      evidence,
			Source:        e.Source,
		})
	}
	return characterGraphDTO{
		BookID:      bookID,
		MaxChapter:  maxChapter,
		MaxProgress: maxProgress,
		Nodes:       nodes,
		Edges:       edges,
	}
}
