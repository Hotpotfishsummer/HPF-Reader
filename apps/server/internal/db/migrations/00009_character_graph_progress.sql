-- +goose Up
-- +goose StatementBegin

-- ---------- M6 人物图谱：全书进度坐标（解耦目录结构）----------
--
-- 为什么增加 book_progress / first_progress（0.0 ~ 1.0）而不只依赖 chapter_index：
-- 电子书目录经常残缺、错位或整本合为一节（尤其是 TXT / MOBI / 粗制 EPUB），
-- 客户端 foliate-js 的 section 下标与服务端 booktext.Extract 的切分章节也未必一一对齐。
-- 按全书正文字符累计占比（0.0 ~ 1.0）记录 mention 与关系的首次出现进度，
-- 即可直接与阅读器的全书阅读进度（location.fraction）对齐，实现目录无关的防剧透揭示。

ALTER TABLE book_mention
    ADD COLUMN IF NOT EXISTS book_progress REAL NOT NULL DEFAULT 0;

ALTER TABLE book_relation
    ADD COLUMN IF NOT EXISTS first_progress REAL NOT NULL DEFAULT 0;

-- 存量数据回填：按每本书已有最大 chapter_index 近似映射到 [0, 1]，
-- 新跑的 entity_normalize / relations_extract 任务会写入精确到段落/字符的进度值。
WITH book_span AS (
    SELECT book_id, GREATEST(MAX(chapter_index), 0) AS max_ch
    FROM book_mention
    GROUP BY book_id
)
UPDATE book_mention m
SET book_progress = CASE
    WHEN s.max_ch > 0 THEN LEAST(1.0, GREATEST(0.0, m.chapter_index::REAL / (s.max_ch + 1)::REAL))
    ELSE 0.0
END
FROM book_span s
WHERE m.book_id = s.book_id AND m.book_progress = 0 AND m.chapter_index > 0;

WITH book_span AS (
    SELECT book_id, GREATEST(MAX(chapter_index), 0) AS max_ch
    FROM book_mention
    GROUP BY book_id
)
UPDATE book_relation r
SET first_progress = CASE
    WHEN s.max_ch > 0 THEN LEAST(1.0, GREATEST(0.0, r.first_chapter::REAL / (s.max_ch + 1)::REAL))
    ELSE 0.0
END
FROM book_span s
WHERE r.book_id = s.book_id AND r.first_progress = 0 AND r.first_chapter > 0;

CREATE INDEX IF NOT EXISTS book_mention_book_progress_idx
    ON book_mention(book_id, book_progress);

CREATE INDEX IF NOT EXISTS book_relation_book_progress_idx
    ON book_relation(book_id, first_progress);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS book_relation_book_progress_idx;
DROP INDEX IF EXISTS book_mention_book_progress_idx;
ALTER TABLE book_relation DROP COLUMN IF EXISTS first_progress;
ALTER TABLE book_mention DROP COLUMN IF EXISTS book_progress;
-- +goose StatementEnd
