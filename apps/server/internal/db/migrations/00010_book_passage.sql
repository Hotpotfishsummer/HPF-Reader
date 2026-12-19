-- +goose Up
-- +goose StatementBegin

-- ---------- v0.6 防剧透 AI 问书 / 前情提要：正文段落索引 ----------
--
-- book_passage 是把整本书正文切成「段落对齐的小片」（约 500 字/片）后的检索单元。
-- 它同时服务两个功能：
--   1. 防剧透 AI 问书（Progress-Aware RAG）：按问题检索相关片段，再交给 LLM 作答；
--   2. 前情提要浮卡：取当前位置之前最近几章的片段作为摘要素材。
--
-- 防剧透的关键列是 progress_start / progress_end（0.0 ~ 1.0）：
-- 与 book_mention.book_progress 同一口径（全书正文 rune 累计占比），
-- 所以问书与人物图谱共用同一道「maxProgress」闸门——读者读到哪，AI 就只知道到哪。
--
-- 这是**可重算输出**：书文件变化（source_hash 不同）时整本替换，不做增量修补。
-- 检索默认在服务端内存里做 BM25（CJK 二元组 + 拉丁单词），不依赖 pgvector，
-- 因此普通 postgres:16 部署也能直接使用。
CREATE TABLE IF NOT EXISTS book_passage (
    book_id        UUID NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    passage_idx    INTEGER NOT NULL,
    chapter_index  INTEGER NOT NULL,
    chapter_title  TEXT NOT NULL DEFAULT '',
    progress_start REAL NOT NULL,
    progress_end   REAL NOT NULL,
    content        TEXT NOT NULL,
    -- source_hash 记录「由哪一版书文件 + 哪一版切片规则」生成，用于判断是否需要重建。
    source_hash    TEXT NOT NULL,
    created_at     TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (book_id, passage_idx)
);

-- 主查询：WHERE book_id = $1 AND progress_start <= $2（防剧透闸门）。
CREATE INDEX IF NOT EXISTS book_passage_progress_idx ON book_passage(book_id, progress_start);

-- +goose StatementEnd

-- +goose Down
DROP TABLE IF EXISTS book_passage;
