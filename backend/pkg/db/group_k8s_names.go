package db

import (
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
)

// backfillGroupK8sNames gives every group that predates Kubernetes names the
// slug of its display name, so no group is left without one.
//
// It refuses, and so does the start of the process, rather than choose: the
// name lands in RBAC on the clusters and cannot be changed afterwards, so when
// two groups slug to the same name, or one slugs to nothing, the administrator
// decides which gets which. They can set the column by hand before the upgrade,
// or on a database that has just been migrated, and the next start keeps it.
func backfillGroupK8sNames(gdb *gorm.DB) error {
	return gdb.Transaction(func(tx *gorm.DB) error {
		var groups []Group
		if err := tx.Select("id", "name", "k8s_name").Order("id asc").Find(&groups).Error; err != nil {
			return fmt.Errorf("read groups: %w", err)
		}
		taken := map[string]string{}
		for _, g := range groups {
			if g.K8sName != "" {
				taken[g.K8sName] = g.Name
			}
		}
		assign := map[uint]string{}
		var problems []string
		for _, g := range groups {
			if g.K8sName != "" {
				continue
			}
			slug := TeamGroupSlug(g.Name)
			switch other, clash := taken[slug]; {
			case !ValidTeamGroupName(slug):
				problems = append(problems, fmt.Sprintf("group %q has no usable Kubernetes name (its name makes %q)", g.Name, slug))
			case clash:
				problems = append(problems, fmt.Sprintf("groups %q and %q both make the Kubernetes name %q", other, g.Name, slug))
			default:
				taken[slug] = g.Name
				assign[g.ID] = slug
			}
		}
		if len(problems) > 0 {
			slices.Sort(problems)
			return fmt.Errorf("refusing to migrate: %s. The Kubernetes name is what clusters are bound to and cannot be changed "+
				"later, so choose it by hand: UPDATE groups SET k8s_name = '<name>' WHERE name = '<group>' (one lowercase "+
				"DNS label per group, unique), then start again", strings.Join(problems, "; "))
		}
		for id, slug := range assign {
			if err := tx.Model(&Group{}).Where("id = ?", id).Update("k8s_name", slug).Error; err != nil {
				return fmt.Errorf("set a group's Kubernetes name: %w", err)
			}
		}
		return nil
	})
}
