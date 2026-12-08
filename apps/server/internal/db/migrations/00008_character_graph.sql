-- +goose Up
-- +goose StatementBegin

-- ---------- M6 人物图谱：mention 坐标与人物关系 ----------
--
-- 为什么需要 book_mention，而不是只靠 book_entity_member：
--
--   book_entity_member 存的是「归一 key → 实体」的**分组结果**（哪些写法算同一人），
--   它回答的是「这个人有哪些名字」。而阅读器 UI 需要的是「这个名字在书里
--   第几章第几段出现过」——悬浮卡、人物出场章节、关系图都建立在**坐标**上。
--   没有坐标，「人物在第 3 章首次登场」这种基本问题都答不出。
--
-- mention 是**可重算输出**（与 book_entity 同一性质）：
-- 每次 entity_normalize 重跑都会整体重建，权威数据仍是 book_correction 日志。
-- 因此这里没有 updated_at——mention 不会被增量修改，只会被整体替换。
CREATE TABLE book_mention (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    book_id       UUID NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    -- entity_id 允许 NULL：LLM 抽到一个写法后、聚类把它归入实体之前，
    -- 以及聚类后被判为「疑似但未确认」的写法，都还没有实体归属。
    -- 用 NULL 而不是「未命名实体」占位行，是因为占位行会污染实体计数。
    entity_id     UUID REFERENCES book_entity(id) ON DELETE CASCADE,
    chapter_index INTEGER NOT NULL,
    -- para_index 是段落序号（对应 booktext.Chapter.Paragraphs 的下标）。
    -- 存段落号而不是字符偏移：段落是稳定的语义边界，EPUB 重排段落时
    -- 字符偏移会全部失效，段落号仍可用于定位（精度损失可接受）。
    para_index    INTEGER NOT NULL,
    -- char_start / char_end 是该 mention 在**段落内**的字符区间（按 rune 计）。
    -- 允许 -1 表示「LLM 只给了段落号、没给精确区间」：坐标是增强信息，
    -- 缺了它 mention 仍然有用（章节级出场统计不受影响），不能因此丢弃数据。
    char_start    INTEGER NOT NULL DEFAULT -1,
    char_end      INTEGER NOT NULL DEFAULT -1,
    -- surface 是原文写法（保留大小写），展示用。
    surface       TEXT NOT NULL,
    -- confidence 是这次抽取的置信度（0..1）。LLM 抽取给 1.0 太武断，
    -- 但确定性回填（术语表命中）可以给满分；区分来源靠 confidence 区间。
    confidence    REAL NOT NULL DEFAULT 0.5,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- 按章节扫描是 UI 的主查询（「这一章里有哪些人物出场」）。
CREATE INDEX book_mention_book_chapter_idx ON book_mention(book_id, chapter_index);
-- 按实体反查全部出场（「这个人出现在哪些章节」）。
CREATE INDEX book_mention_entity_idx ON book_mention(entity_id);

-- ---------- 人物关系（M6 二期，本期建表不填逻辑）----------
--
-- book_relation 存实体间的有向关系（A 是 B 的父亲 / A 与 B 是夫妻…）。
--
-- 为什么现在建表而不是等关系抽取实现：
-- 与 00006 先建 book_correction 的理由相同——这是**数据契约**。
-- 关系抽取（LLM 按章判读）是独立子系统，但「关系怎么存、怎么防重」
-- 必须先定死，否则有了真实用户数据再改结构，迁移成本极高。
CREATE TABLE book_relation (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    book_id      UUID NOT NULL REFERENCES books(id) ON DELETE CASCADE,
    from_entity  UUID NOT NULL REFERENCES book_entity(id) ON DELETE CASCADE,
    to_entity    UUID NOT NULL REFERENCES book_entity(id) ON DELETE CASCADE,
    -- rel_type 是机器可枚举的关系类（family / romantic / rival / ally / other…），
    -- rel_label 是给人看的自由文本（「养父」「前女友」）。
    -- 分开存：type 用于图渲染分组与过滤，label 用于展示；
    -- 只存 label 会让「按家族关系筛选」变成脆弱的字符串匹配。
    rel_type     TEXT NOT NULL,
    rel_label    TEXT NOT NULL DEFAULT '',
    confidence   REAL NOT NULL DEFAULT 0.5,
    -- first_chapter 是该关系在书中首次得到支撑的章节号，
    -- 用于「关系随剧情推进」的时间轴展示。
    first_chapter INTEGER NOT NULL DEFAULT 0,
    -- evidence 是支撑这段关系的原文摘录（短句），供 UI 展示「为什么这么判」。
    evidence     TEXT NOT NULL DEFAULT '',
    -- source 标记来源，取值与 api/openapi.yaml 的 CharacterGraphEdge.source 严格一致：
    --   cooccur  零 LLM 的共现弱边（同章共现计算产出，可被重跑整体重建）
    --   llm      LLM 抽取的语义关系（二期；可被重跑更新）
    --   user     用户手工确认（不可重算输入，重跑不得覆盖）
    -- 与 glossary_terms.source 的三值（user_confirmed/llm_extracted/deterministic）
    -- 是两套不同枚举：术语表没有「共现」这种来源，关系图也没有「确定性规则」来源。
    source       TEXT NOT NULL DEFAULT 'llm',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- 同一对实体同一类关系只存一行：重跑时 UPSERT 更新置信度与证据，
    -- 而不是堆一堆重复行让用户去重。
    UNIQUE (book_id, from_entity, to_entity, rel_type)
);

ALTER TABLE book_relation ADD CONSTRAINT book_relation_source_check
    CHECK (source IN ('cooccur', 'llm', 'user'));

-- 「第 N 章时人物关系网长什么样」是时间轴视图的主查询。
CREATE INDEX book_relation_book_chapter_idx ON book_relation(book_id, first_chapter);

-- +goose StatementEnd

-- +goose Down
-- +goose StatementBegin
DROP INDEX IF EXISTS book_relation_book_chapter_idx;
DROP TABLE IF EXISTS book_relation;
DROP INDEX IF EXISTS book_mention_entity_idx;
DROP INDEX IF EXISTS book_mention_book_chapter_idx;
DROP TABLE IF EXISTS book_mention;
-- +goose StatementEnd
