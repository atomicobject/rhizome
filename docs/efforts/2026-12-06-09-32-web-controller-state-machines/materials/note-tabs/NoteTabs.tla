---- MODULE NoteTabs ----
\* useNoteTabs (web/src/components/useNoteTabs.ts): the vault-load race.
\* Tabs: Home (always there), one note "a", and at most one page ("p" or "q":
\* a view, search, or collection). The URL names what is on screen. The vault
\* name arrives late (status read), and until it does the hook keeps the tabs
\* in memory, records early closes (preHydration* refs), and does not write
\* sessionStorage. When it arrives, the hook merges stored tabs in.
\*
\* Every URL change runs the hook's location effects in the same step
\* (note effect opens the note, view/search effect replaces the page, Home
\* effect drops the page). Effects commit unflagged: commitTabs(next) without
\* userInteraction. Commands open/openView/openSearch/close commit flagged.
\*
\* Fixed = FALSE models that hook. Fixed = TRUE models noteTabsMachine.ts:
\* while the vault name is unknown (before the first load or after a drop)
\* every removal is recorded whatever caused it, and every load merges the
\* tabs on screen with the stored ones that were not removed. Under a note,
\* the page on screen wins over a stored one.
EXTENDS FiniteSets

CONSTANTS
    VaultCanDrop,          \* the hook's vaultName -> null branch after hydration
    UrlChangesBeforeLoad,  \* Back/Forward or other surfaces may move the URL before the vault loads
    Fixed                  \* FALSE: the old useNoteTabs; TRUE: noteTabsMachine.ts

Note == "a"
Pages == {"p", "q"}
None == "none"
Home == "home"
Tabs == {Note} \cup Pages

VARIABLES
    note,     \* note tab "a" is open
    page,     \* the one page tab, or None
    url,      \* Home, Note, or a page: what the address bar shows
    phase,    \* "loading" (vaultName null, never hydrated), "loaded", "dropped" (null after hydration)
    stored,   \* sessionStorage tabs for the vault
    touched,  \* preHydrationInteractionRef (always FALSE when Fixed: the machine has no such flag)
    tomb,     \* preHydrationClosedPaths/TabIDs/SearchIdentities refs; when Fixed, the waiting vault's closed set
    gone,     \* ghost: tabs the user saw leave while the vault was not loaded, not reopened since
    lost,     \* ghost: tabs on screen that the last vault load removed
    revived   \* ghost: tabs from `gone` that the last vault load brought back

vars == <<note, page, url, phase, stored, touched, tomb, gone, lost, revived>>

OpenOf(n, pg) == (IF n THEN {Note} ELSE {}) \cup (IF pg = None THEN {} ELSE {pg})
Open == OpenOf(note, page)
StoredOpen == OpenOf(stored.note, stored.page)
Saved(n, pg) == [note |-> n, page |-> pg]

\* activeIdForLocation: the URL's tab if it is open, else Home.
Active == IF url \in Open THEN url ELSE Home

\* Location effects after the URL becomes u: note effect, view/search effect, Home effect.
NoteAfter(n, u) == n \/ u = Note
PageAfter(pg, u) == IF u \in Pages THEN u ELSE IF u = Home THEN None ELSE pg

\* One commit while the vault is not loaded, or a persisted commit once it is.
\* flaggedGone: tabs a flagged (user command) commit removed; they get tombstones.
\* When Fixed, every tab a commit removes while the name is unknown gets one.
Commit(n, pg, u, flaggedGone, flagged) ==
    LET newOpen == OpenOf(n, pg) IN
    /\ note' = n
    /\ page' = pg
    /\ url' = u
    /\ touched' = (~Fixed /\ (touched \/ (flagged /\ phase = "loading")))
    /\ tomb' = IF Fixed
               THEN (IF phase = "loaded" THEN tomb ELSE tomb \cup (Open \ newOpen))
               ELSE (IF phase = "loading" THEN tomb \cup flaggedGone ELSE tomb)
    /\ gone' = IF phase = "loaded" THEN {} ELSE (gone \cup (Open \ newOpen)) \ newOpen
    /\ stored' = IF phase = "loaded" THEN Saved(n, pg) ELSE stored
    /\ lost' = {}
    /\ revived' = {}
    /\ UNCHANGED phase

Init ==
    /\ url \in {Home, Note, "p"}
    /\ stored \in {Saved(FALSE, None), Saved(TRUE, "q")}
    \* tabsForLocation(location) with nothing stored yet
    /\ note = (url = Note)
    /\ page = IF url \in Pages THEN url ELSE None
    /\ phase = "loading"
    /\ touched = FALSE
    /\ tomb = {}
    /\ gone = {}
    /\ lost = {}
    /\ revived = {}

\* open(path) in activate mode
YouOpenTheNote ==
    /\ url \in {Home, Note} \cup Pages
    /\ Commit(TRUE, PageAfter(page, Note), Note, {}, TRUE)

\* open(path, { mode: "beside" }): no URL change
YouOpenTheNoteBeside ==
    /\ Active # Note
    /\ Commit(TRUE, page, url, {}, TRUE)

\* openView / openSearch / openCollection: replaces the page
YouOpenAPage ==
    /\ url \in {Home, Note} \cup Pages
    /\ \E x \in Pages :
           Commit(note, x, x, IF page \in Pages /\ page # x THEN {page} ELSE {}, TRUE)

\* close(id) on an open tab. Closing the shown tab moves to the right
\* neighbor, else the left one, else Home, in [Home, page?, note?].
YouCloseATab ==
    \E t \in Open :
        LET n == note /\ t # Note
            pg == IF t = page THEN None ELSE page
            next == IF Active # t THEN url
                    ELSE IF t = Note THEN (IF page # None THEN page ELSE Home)
                    ELSE (IF note THEN Note ELSE Home)
        IN Commit(NoteAfter(n, next), PageAfter(pg, next), next, {t}, TRUE)

\* activate(id): writes the URL only; the Home effect then drops the page unflagged
YouSwitchTabs ==
    \E t \in Open \cup {Home} :
        /\ t # Active
        /\ Commit(NoteAfter(note, t), PageAfter(page, t), t, {}, FALSE)

\* Back/Forward, or another surface writing a Notes URL
TheURLChangesElsewhere ==
    /\ UrlChangesBeforeLoad \/ phase # "loading"
    /\ \E u \in {Home, Note} \cup Pages :
           /\ u # url
           /\ Commit(NoteAfter(note, u), PageAfter(page, u), u, {}, FALSE)

\* The hydration effect: mergeInitialTabs after an early user command,
\* else tabsForLocation(location, stored); then onePage(location).
\* When Fixed: nameVault always merges (restoredTabs with the tabs on screen).
Hydrate(fresh) ==
    LET merge == Fixed \/ (fresh /\ touched)
        keep == StoredOpen \ tomb
        n == IF merge THEN note \/ Note \in keep ELSE stored.note \/ url = Note
        \* onePage: the URL's page; under a note, the LAST page in the list,
        \* and stored tabs come after the current ones.
        \* When Fixed (pageUnderNote): the page on screen, else the stored one.
        storedPage == IF stored.page \in keep THEN stored.page ELSE None
        pg == IF url \in Pages THEN url
              ELSE IF url = Home THEN None
              ELSE IF Fixed THEN (IF page # None THEN page ELSE storedPage)
              ELSE IF merge THEN (IF storedPage # None THEN storedPage ELSE page)
              ELSE stored.page
        newOpen == OpenOf(n, pg)
    IN /\ note' = n
       /\ page' = pg
       /\ stored' = Saved(n, pg)
       /\ lost' = Open \ newOpen
       /\ revived' = (newOpen \ Open) \cap gone
       /\ phase' = "loaded"
       /\ touched' = FALSE
       /\ tomb' = {}
       /\ gone' = {}
       /\ UNCHANGED url

\* The status read returns the vault name for the first time.
TheVaultLoads ==
    /\ phase = "loading"
    /\ Hydrate(TRUE)

\* vaultName goes back to null: tabsForLocation(location) with nothing stored.
TheVaultGoesAway ==
    /\ VaultCanDrop
    /\ phase = "loaded"
    /\ note' = (url = Note)
    /\ page' = IF url \in Pages THEN url ELSE None
    /\ phase' = "dropped"
    /\ lost' = {}
    /\ revived' = {}
    /\ UNCHANGED <<url, stored, touched, tomb, gone>>

\* vaultName returns: hasHydratedRef is already true, so no merge (unless Fixed).
TheVaultComesBack ==
    /\ phase = "dropped"
    /\ Hydrate(FALSE)

Next ==
    \/ YouOpenTheNote
    \/ YouOpenTheNoteBeside
    \/ YouOpenAPage
    \/ YouCloseATab
    \/ YouSwitchTabs
    \/ TheURLChangesElsewhere
    \/ TheVaultLoads
    \/ TheVaultGoesAway
    \/ TheVaultComesBack

Spec == Init /\ [][Next]_vars

\* ---- Rules ----

\* The tab the URL shows is open, so the strip and the page agree.
ShownTabIsOpen == url = Home \/ url \in Open

\* Home never keeps a page behind it.
HomeHasNoPage == url = Home => page = None

\* Once the vault has loaded, storage holds exactly the open tabs.
StorageMatchesTabs == phase = "loaded" => stored = Saved(note, page)

\* Loading the vault never closes the note tab you had open.
LoadKeepsOpenNote == Note \notin lost

\* Loading the vault never replaces or closes the page you had open.
LoadKeepsOpenPage == lost \cap Pages = {}

\* Loading the vault never reopens a note you closed while it loaded.
LoadKeepsClosedNoteClosed == Note \notin revived

\* Loading the vault never reopens a page that left while it loaded.
LoadKeepsClosedPageClosed == revived \cap Pages = {}

====
