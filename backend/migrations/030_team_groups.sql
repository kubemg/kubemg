-- 030 — team groups: a KubeMG group asserted to a cluster as kubemg:g:<name>.
--
-- Reference DDL. The schema is applied by db.Migrate (AutoMigrate); this file
-- exists because on an on-prem install the database is often owned by a DBA who
-- will not read struct tags and may pre-apply a change under change control.
-- Every statement is idempotent. If this and the Go code disagree, the Go code
-- is what ran.

-- The team group names an administrator confirmed the cluster's applied agent
-- package allows, comma-separated. Empty on every existing cluster, so nothing
-- new is asserted until a package is re-applied and the re-apply confirmed.
ALTER TABLE clusters ADD COLUMN IF NOT EXISTS agent_team_groups text;

-- Team groups a call's grant named but KubeMG did not assert, because the
-- cluster's agent was not yet confirmed to allow them. Comma-separated.
ALTER TABLE audit_events ADD COLUMN IF NOT EXISTS withheld_team_groups text;

-- The name a group has on a cluster, kubemg:g:<k8s_name>. The display name in
-- groups.name stays free text. Empty until db.Migrate fills it with the slug of
-- the display name; it refuses to when two groups would get the same slug (or
-- one gets none) and says which, so the name that ends up in RBAC is chosen by a
-- person. To choose it ahead of the upgrade, run this file and then
--   UPDATE "groups" SET k8s_name = '<name>' WHERE name = '<group>';
-- with one lowercase DNS label per group. It is never changed afterwards:
-- RoleBindings in the clusters are bound to it.
ALTER TABLE "groups" ADD COLUMN IF NOT EXISTS k8s_name varchar(63) NOT NULL DEFAULT '';
CREATE UNIQUE INDEX IF NOT EXISTS idx_groups_k8s_name ON "groups" (k8s_name) WHERE k8s_name <> '';
