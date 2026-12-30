package tenancy

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSubjectLabellerNamesOrganizationsAndProjects(t *testing.T) {
	db := newQuotaTestDB(t)
	ctx := context.Background()
	require.NoError(t, db.Create(&Organization{
		ID: "org-a", DisplayName: "Alpha", State: StateActive,
	}).Error)
	require.NoError(t, db.Create(&Organization{
		ID: "org-b", DisplayName: "", State: StateActive,
	}).Error)
	require.NoError(t, db.Create(&Project{
		ID: "p1", OrganizationID: "org-a", DisplayName: "Project One", State: StateActive,
	}).Error)
	require.NoError(t, db.Create(&Project{
		ID: "p2", OrganizationID: "org-a", DisplayName: "", State: StateActive,
	}).Error)
	require.NoError(t, db.Create(&ProjectMember{
		ProjectID: "p1", UserID: "u1", Role: RoleMember, JoinedAt: time.Now().UTC(),
	}).Error)
	require.NoError(t, db.Create(&ProjectMember{
		ProjectID: "p2", UserID: "u1", Role: RoleMember, JoinedAt: time.Now().UTC(),
	}).Error)

	labeller := NewSubjectLabeller(db)
	orgs, err := labeller.LabelOrganizations(ctx, []string{"org-a", "org-b", "missing"})
	require.NoError(t, err)
	assert.Equal(t, "Alpha", orgs["org-a"])
	assert.Equal(t, "org-b", orgs["org-b"], "an empty display name falls back to the id")
	assert.NotContains(t, orgs, "missing")

	projects, err := labeller.LabelProjects(ctx, []string{"p1", "p2", "missing"})
	require.NoError(t, err)
	assert.Equal(t, "Project One", projects["p1"])
	assert.Equal(t, "p2", projects["p2"])
	assert.NotContains(t, projects, "missing")

	emptyOrgs, err := labeller.LabelOrganizations(ctx, nil)
	require.NoError(t, err)
	assert.Empty(t, emptyOrgs)
	emptyProjects, err := labeller.LabelProjects(ctx, []string{})
	require.NoError(t, err)
	assert.Empty(t, emptyProjects)

	ids, err := labeller.ProjectsForUser(ctx, "u1")
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"p1", "p2"}, ids)
	ids, err = labeller.ProjectsForUser(ctx, "")
	require.NoError(t, err)
	assert.Nil(t, ids)
}
