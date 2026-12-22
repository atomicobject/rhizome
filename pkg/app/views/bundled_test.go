package views

import (
	"bytes"
	"context"
	"fmt"
	ontoschema "github.com/atomicobject/rhizome/pkg/ontology/schema"
	"testing"
	"testing/fstest"

	"github.com/atomicobject/rhizome/pkg/ontology/viewconfig"
	"github.com/stretchr/testify/require"
)

func bundledGroupViews() fstest.MapFS {
	fsys := fstest.MapFS{}
	for i, view := range []struct{ id, name, file string }{
		{BriefingViewID, "Briefing", "briefing"},
		{TraceViewID, "Trace", "trace"},
		{SectionsViewID, "Sections", "sections"},
	} {
		fsys["group/"+view.file+".yaml"] = &fstest.MapFile{Data: fmt.Appendf(nil,
			"apiVersion: rhizome.view.v1\nid: %s\nname: %s\nsource: {kind: custom, entry: %s.tsx}\nmount: {kind: group, group: \"*\", order: %d}\n",
			view.id, view.name, view.file, i+1)}
		fsys["group/"+view.file+".tsx"] = &fstest.MapFile{Data: []byte("export default function View() { return null }\n")}
	}
	return fsys
}

// deliverySchema has a Delivery group with two roots (Spec, Effort) where an
// effort links its spec, and a Library group with one interface root whose two
// implementors never link to each other.
func deliverySchema() *ontoschema.Schema {
	return &ontoschema.Schema{
		Types: map[string]*ontoschema.NoteType{
			"Spec":   {Name: "Spec", Role: ontoschema.TypeRoleNote, DisplayGroup: "Delivery"},
			"Effort": {Name: "Effort", Role: ontoschema.TypeRoleNote, DisplayGroup: "Delivery", Fields: []*ontoschema.Field{{Name: "spec", Kind: ontoschema.FieldKindLink, TypeName: "Spec"}}},
			"Book":   {Name: "Book", Role: ontoschema.TypeRoleNote, Implements: []string{"Item"}, Fields: []*ontoschema.Field{{Name: "sequel", Kind: ontoschema.FieldKindLink, TypeName: "Book"}}},
			"Paper":  {Name: "Paper", Role: ontoschema.TypeRoleNote, Implements: []string{"Item"}},
		},
		Interfaces: map[string]*ontoschema.InterfaceType{"Item": {Name: "Item", DisplayGroup: "Library"}},
	}
}

func choiceViewIDs(target ViewTarget) []string {
	var ids []string
	for _, choice := range target.Choices {
		if choice.ViewID != "" {
			ids = append(ids, choice.ViewID)
		}
	}
	return ids
}

func TestBundledViewsJoinCatalogWithOrigin(t *testing.T) {
	t.Parallel()
	repository := customDefinition("team", viewconfig.MountSpec{Kind: viewconfig.MountKindStandalone})
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Views: []viewconfig.ViewDefinition{repository}, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.Empty(t, catalog.Issues)
	origins := map[string]viewconfig.Origin{}
	for _, entry := range catalog.Views {
		origins[entry.ID] = entry.Origin
	}
	require.Equal(t, viewconfig.OriginRepository, origins["team"])
	require.Equal(t, viewconfig.OriginBundled, origins[BriefingViewID])
	require.Equal(t, viewconfig.OriginBundled, origins[SectionsViewID])
	require.Equal(t, viewconfig.OriginGenerated, origins[viewconfig.GeneratedTypeID("Spec")])
}

func TestRepositoryViewReplacesBundledViewWithSameID(t *testing.T) {
	t.Parallel()
	ejected := customDefinition(BriefingViewID, viewconfig.MountSpec{Kind: viewconfig.MountKindGroup, Group: "*", Order: 1})
	ejected.Name = "Our briefing"
	service := New(ServiceOptions{Schema: deliverySchema(), Views: []viewconfig.ViewDefinition{ejected}, Bundled: bundledGroupViews()})
	catalog, err := service.Catalog(context.Background())
	require.NoError(t, err)
	require.Empty(t, catalog.Issues)
	count := 0
	for _, entry := range catalog.Views {
		if entry.ID == BriefingViewID {
			count++
		}
	}
	require.Equal(t, 1, count)
	entry, err := service.View(context.Background(), BriefingViewID)
	require.NoError(t, err)
	require.Equal(t, viewconfig.OriginRepository, entry.Origin)
	require.Equal(t, "Our briefing", entry.Name)
	delivery := findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")
	require.Equal(t, viewChoiceID(BriefingViewID, "custom"), delivery.DefaultChoiceID, "the replacement keeps the id's default-by-shape")
	var names []string
	for _, choice := range delivery.Choices {
		names = append(names, choice.Name)
	}
	require.Equal(t, []string{"Types", "Our briefing", "Trace", "Sections"}, names, "the repository copy takes the bundled Briefing's slot, once")
}

func TestGroupDefaultFollowsShapeWithoutAuthoredDefault(t *testing.T) {
	t.Parallel()
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	delivery := findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")
	require.Equal(t, viewChoiceID(BriefingViewID, "custom"), delivery.DefaultChoiceID, "two roots open Briefing")
	library := findTarget(t, catalog, viewconfig.MountKindGroup, "Library")
	require.Equal(t, viewChoiceID(SectionsViewID, "custom"), library.DefaultChoiceID, "one root opens Sections")
	for _, target := range []ViewTarget{delivery, library} {
		require.Equal(t, "builtin:overview", target.Choices[0].ID, "Overview stays selectable")
	}
}

// The schema says what a group may hold; the default follows what it does hold.
func TestGroupDefaultFollowsTheMembersThatHoldNotes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"two members with notes", map[string]string{"tasks/a.md": "# A\n", "meetings/m.md": "# M\n"}, BriefingViewID},
		{"one member with notes", map[string]string{"tasks/a.md": "# A\n", "tasks/b.md": "# B\n"}, SectionsViewID},
		{"two types of one interface", map[string]string{"meetings/m.md": "# M\n", "workshops/w.md": "# W\n"}, SectionsViewID},
		{"no notes", nil, SectionsViewID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			service, _ := newTypeViewsService(t, tc.files)
			service.opts.Bundled = bundledGroupViews()
			catalog, err := service.Catalog(context.Background())
			require.NoError(t, err)
			require.Equal(t, viewChoiceID(tc.want, "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Other").DefaultChoiceID)
		})
	}
}

func TestGroupDefaultFallsBackToTheOtherBundledView(t *testing.T) {
	t.Parallel()
	broken := bundledGroupViews()
	delete(broken, "group/briefing.tsx")
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Bundled: broken}).Catalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, viewChoiceID(SectionsViewID, "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery").DefaultChoiceID,
		"two roots with a broken Briefing open Sections")

	hidden := bundledGroupViews()
	yaml := hidden["group/sections.yaml"]
	yaml.Data = append(bytes.TrimSuffix(yaml.Data, []byte("}\n")), []byte(", hidden: true}\n")...)
	catalog, err = New(ServiceOptions{Schema: deliverySchema(), Bundled: hidden}).Catalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, viewChoiceID(BriefingViewID, "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Library").DefaultChoiceID,
		"one root with a hidden Sections opens Briefing")
}

func TestAuthoredGroupDefaultsOutrankBundledDefault(t *testing.T) {
	t.Parallel()
	exact := customDefinition("delivery", viewconfig.MountSpec{Kind: viewconfig.MountKindGroup, Group: "Delivery", Default: true})
	generic := customDefinition("any-group", viewconfig.MountSpec{Kind: viewconfig.MountKindGroup, Group: "*", Default: true})
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Views: []viewconfig.ViewDefinition{exact, generic}, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, viewChoiceID("delivery", "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery").DefaultChoiceID)
	require.Equal(t, viewChoiceID("any-group", "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Library").DefaultChoiceID)
}

func TestTraceIsOfferedOnlyForLinkedGroups(t *testing.T) {
	t.Parallel()
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.Equal(t, []string{BriefingViewID, TraceViewID, SectionsViewID}, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")),
		"an effort links its spec")
	require.Equal(t, []string{BriefingViewID, SectionsViewID}, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Library")),
		"a book linking another book is a self link, not a link between member types")
}

func TestTraceResolvesInterfaceRootsThroughImplementors(t *testing.T) {
	t.Parallel()
	schema := deliverySchema()
	schema.Types["Review"] = &ontoschema.NoteType{Name: "Review", Role: ontoschema.TypeRoleNote, DisplayGroup: "Library",
		Fields: []*ontoschema.Field{{Name: "subject", Kind: ontoschema.FieldKindLink, TypeName: "Item"}}}
	catalog, err := New(ServiceOptions{Schema: schema, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.Contains(t, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Library")), TraceViewID,
		"a review links the Item root, which stands for books and papers")
}

func TestTraceIgnoresLinksWithinOneRootAndToBroadInterfaces(t *testing.T) {
	t.Parallel()
	schema := deliverySchema()
	schema.Types["Paper"].Fields = []*ontoschema.Field{{Name: "cites", Kind: ontoschema.FieldKindLink, TypeName: "Item", List: true}}
	schema.Interfaces["Note"] = &ontoschema.InterfaceType{Name: "Note"}
	schema.Types["Spec"].Implements = []string{"Note"}
	schema.Types["Effort"].Fields = []*ontoschema.Field{{Name: "about", Kind: ontoschema.FieldKindLink, TypeName: "Note"}}
	catalog, err := New(ServiceOptions{Schema: schema, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.NotContains(t, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Library")), TraceViewID,
		"papers citing books stay inside the Item root")
	require.NotContains(t, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")), TraceViewID,
		"a link typed by a non-member interface does not connect member roots")
}

// Trace's rows and columns come from the bundled view's planMembers, which
// claims each concrete node type for the first member in the API's member
// order (rail labels, not names). Applicability must claim the same way.
func TestTraceClaimsTypesInRailOrder(t *testing.T) {
	t.Parallel()
	schema := &ontoschema.Schema{
		Types: map[string]*ontoschema.NoteType{
			// Shared implements both roots; the Beta root's label sorts first, so
			// Beta claims it, and a Solo link to Shared crosses roots.
			"Shared": {Name: "Shared", Role: ontoschema.TypeRoleNote, Implements: []string{"Alpha", "Beta"}},
			"Solo":   {Name: "Solo", Role: ontoschema.TypeRoleNote, Implements: []string{"Alpha"}, Fields: []*ontoschema.Field{{Name: "shared", Kind: ontoschema.FieldKindLink, TypeName: "Shared"}}},
			"Other":  {Name: "Other", Role: ontoschema.TypeRoleNote, Implements: []string{"Beta"}},
		},
		Interfaces: map[string]*ontoschema.InterfaceType{
			"Alpha": {Name: "Alpha", PluralLabel: "Zeta things", DisplayGroup: "Pair"},
			"Beta":  {Name: "Beta", PluralLabel: "Alpha things", DisplayGroup: "Pair"},
		},
	}
	catalog, err := New(ServiceOptions{Schema: schema, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.Contains(t, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Pair")), TraceViewID)
}

func TestTraceCountsOnlyNodeImplementors(t *testing.T) {
	t.Parallel()
	schema := deliverySchema()
	schema.Types["Shelf"] = &ontoschema.NoteType{Name: "Shelf", Role: ontoschema.TypeRoleNote, DisplayGroup: "Library"}
	schema.Types["Blurb"] = &ontoschema.NoteType{Name: "Blurb", Role: ontoschema.TypeRoleSection, Implements: []string{"Item"},
		Fields: []*ontoschema.Field{{Name: "shelf", Kind: ontoschema.FieldKindLink, TypeName: "Shelf"}}}
	catalog, err := New(ServiceOptions{Schema: schema, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	require.NotContains(t, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Library")), TraceViewID,
		"a section type has no records for Trace to show")
}

func TestBundledEntriesAreValidatedInTheirOwnFilesystem(t *testing.T) {
	t.Parallel()
	fsys := bundledGroupViews()
	delete(fsys, "group/trace.tsx")
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Bundled: fsys}).Catalog(context.Background())
	require.NoError(t, err)
	require.Len(t, catalog.Issues, 1)
	require.Equal(t, "custom_entry_not_found", catalog.Issues[0].Code)
	require.Equal(t, TraceViewID, catalog.Issues[0].View)
	require.NotContains(t, choiceViewIDs(findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")), TraceViewID)
}

func TestNoBundledViewsKeepsOverviewGroupDefault(t *testing.T) {
	t.Parallel()
	catalog, err := New(ServiceOptions{Schema: deliverySchema()}).Catalog(context.Background())
	require.NoError(t, err)
	delivery := findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")
	require.Equal(t, "builtin:overview", delivery.DefaultChoiceID)
	require.Equal(t, "Types", delivery.Choices[0].Name, "the navigation fallback does not borrow Overview's name")
}

func TestBundledGroupViewsAreStandardChoicesBeforeCustomOnes(t *testing.T) {
	t.Parallel()
	team := customDefinition("team-dashboard", viewconfig.MountSpec{Kind: viewconfig.MountKindGroup, Group: "Delivery"})
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Views: []viewconfig.ViewDefinition{team}, Bundled: bundledGroupViews()}).Catalog(context.Background())
	require.NoError(t, err)
	delivery := findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery")
	var standard, custom []string
	for _, choice := range delivery.Choices {
		if choice.Custom {
			custom = append(custom, choice.ViewID)
		} else if choice.ViewID != "" {
			standard = append(standard, choice.ViewID)
		}
	}
	require.Equal(t, []string{BriefingViewID, TraceViewID, SectionsViewID}, standard, "the switcher shows group views as plain segments")
	require.Equal(t, []string{"team-dashboard"}, custom)
	require.Equal(t, "team-dashboard", delivery.Choices[len(delivery.Choices)-1].ViewID, "custom choices follow the standard ones")
}

func TestBundledScopeDefinitionsHaveStandardSlots(t *testing.T) {
	t.Parallel()
	bundled := bundledGroupViews()
	for _, v := range []struct{ file, id, name, kind, extra string }{
		{"overview", OverviewViewID, "Overview", "group", ", group: '*'"},
		{"workspace-overview", WorkspaceOverviewViewID, "Overview", "workspace", ""},
		{"workspace-briefing", WorkspaceBriefingViewID, "Briefing", "workspace", ""},
	} {
		bundled["group/"+v.file+".yaml"] = &fstest.MapFile{Data: fmt.Appendf(nil, "apiVersion: rhizome.view.v1\nid: %s\nname: %s\nsource: {kind: custom, entry: %s.tsx}\nmount: {kind: %s%s, order: 99}\n", v.id, v.name, v.file, v.kind, v.extra)}
		bundled["group/"+v.file+".tsx"] = &fstest.MapFile{Data: []byte("export default null")}
	}
	catalog, err := New(ServiceOptions{Schema: deliverySchema(), Bundled: bundled}).Catalog(context.Background())
	require.NoError(t, err)
	require.Empty(t, catalog.Issues)
	workspace := findTarget(t, catalog, viewconfig.MountKindWorkspace, "")
	require.Equal(t, HomeChoiceID, workspace.Choices[0].ID, "Home leads All notes")
	require.Equal(t, []string{WorkspaceBriefingViewID, WorkspaceOverviewViewID}, choiceViewIDs(workspace))
	require.Equal(t, HomeChoiceID, workspace.DefaultChoiceID, "All notes opens Home without an authored default")
	for _, c := range workspace.Choices[1:] {
		require.False(t, c.Custom)
		require.NotEqual(t, "overview", c.Renderer)
	}
	for _, group := range []string{"Delivery", "Library"} {
		target := findTarget(t, catalog, viewconfig.MountKindGroup, group)
		require.Equal(t, BriefingViewID, target.Choices[0].ViewID)
		require.Equal(t, OverviewViewID, target.Choices[1].ViewID)
		for _, c := range target.Choices {
			require.NotEqual(t, "builtin:overview", c.ID)
		}
	}
	require.Equal(t, viewChoiceID(BriefingViewID, "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Delivery").DefaultChoiceID)
	require.Equal(t, viewChoiceID(SectionsViewID, "custom"), findTarget(t, catalog, viewconfig.MountKindGroup, "Library").DefaultChoiceID)
}
