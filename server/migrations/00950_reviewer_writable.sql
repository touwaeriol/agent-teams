-- +goose Up
-- The reviewer may write (#153): a run's read_only only means "no branch of its own", what the
-- session can do follows the role, and a review often needs to run tests or scratch files. The
-- reviewer preset is no longer read-only; role templates made from it follow, and the preset's
-- old texts (which told it it was read-only) become the new ones where the user left them as they were.
UPDATE at_roles SET read_only = false WHERE role = 'reviewer' AND read_only;
UPDATE at_roles SET description = '审查每个开发任务的改动，不改被审代码'
WHERE role = 'reviewer' AND description = '只读审查每个开发任务的改动，不改代码';
UPDATE at_roles SET instructions = replace(instructions, '你是只读审查子代理，不要改代码。', '你是审查子代理，不要改被审的代码（可以跑测试、写临时文件来验证）。')
WHERE role = 'reviewer' AND instructions LIKE '你是只读审查子代理，不要改代码。%';

-- +goose Down
-- Not reversible: which reviewers were read-only is not recorded, and a writable reviewer is valid before 00950.
