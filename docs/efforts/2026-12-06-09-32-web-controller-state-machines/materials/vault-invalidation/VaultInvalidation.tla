---- MODULE VaultInvalidation ----
\* web/src/query/VaultInvalidationBridge.tsx with openReconnectingEventSource
\* (web/src/api/eventStream.ts) and the server's /api/v1/events handler
\* (pkg/app/web/global_events.go, event_stream.go).
\*
\* Time is modeled as explicit timer-fire actions. One timing fact is kept:
\* the 5 s graph timer outlasts the 750 ms index window armed at the same
\* instant (gWaitsW). Ghost variables (*Owed, *Known, gStale, outage, flag)
\* exist only for the rules.
EXTENDS Naturals

CONSTANTS
    QueueCap,
    FixOutageBeforeFirstOpen, \* what-if: an open after any seen failure refreshes all (FALSE = the code)
    FixReconnectDropsPending, \* what-if: the reconnect refresh drops a pending window refetch (FALSE = the code)
    FixGraphArmsOnEvent       \* what-if: an index event arms the graph timer when none is pending, and
                              \* a window-close refetch never does (FALSE = the code)

VARIABLES
    mounted,    \* the bridge's effect is live
    link,       \* "connecting" | "open" | "down" (browser gave up, 3 s reopen timer armed) | "stopped"
    pristine,   \* first connection attempt after page load, not yet opened or failed
    connected,  \* the bridge's `connected` flag: some source has opened
    qIdx,       \* index events the server queued on the open connection
    qVal,       \* validation events the server queued on the open connection
    win,        \* indexWindow timer armed
    pending,    \* indexPending
    gTimer,     \* globalGraphTimer armed
    gWaitsW,    \* gTimer was armed with the current window, so it cannot fire before it closes
    idxOwed,    \* ghost: a server index change no index refetch has covered
    graphOwed,  \* ghost: a server index change no graph refresh has covered
    valOwed,    \* ghost: a server validation change no validation refresh has covered
    idxKnown,   \* ghost: the client received an index event no index refetch has covered
    graphKnown, \* ghost: the client received an index event no graph refresh has covered
    gStale,     \* ghost: an index refetch carried an event the graph has not seen, and no graph refresh followed
    outage,     \* ghost: the client saw the stream fail since it last opened
    flag        \* ghost: what the last step did wrong, if anything

vars == << mounted, link, pristine, connected, qIdx, qVal, win, pending, gTimer,
           gWaitsW, idxOwed, graphOwed, valOwed, idxKnown, graphKnown,
           gStale, outage, flag >>

Links == {"connecting", "open", "down", "stopped"}
Flags == {"ok", "wastedIndex", "wastedGraph", "skippedRefresh"}

TypeOK ==
    /\ mounted \in BOOLEAN /\ link \in Links /\ pristine \in BOOLEAN
    /\ connected \in BOOLEAN /\ qIdx \in 0..QueueCap /\ qVal \in 0..QueueCap
    /\ win \in BOOLEAN /\ pending \in BOOLEAN /\ gTimer \in BOOLEAN /\ gWaitsW \in BOOLEAN
    /\ idxOwed \in BOOLEAN /\ graphOwed \in BOOLEAN /\ valOwed \in BOOLEAN
    /\ idxKnown \in BOOLEAN /\ graphKnown \in BOOLEAN /\ gStale \in BOOLEAN
    /\ outage \in BOOLEAN /\ flag \in Flags

Init ==
    /\ mounted = TRUE
    /\ link = "connecting"
    /\ pristine = TRUE
    /\ connected = FALSE
    /\ qIdx = 0 /\ qVal = 0
    /\ win = FALSE /\ pending = FALSE
    /\ gTimer = FALSE /\ gWaitsW = FALSE
    /\ idxOwed = FALSE /\ graphOwed = FALSE /\ valOwed = FALSE
    /\ idxKnown = FALSE /\ graphKnown = FALSE /\ gStale = FALSE
    /\ outage = FALSE
    /\ flag = "ok"

\* ---- server ----------------------------------------------------------------

\* Page-load assumption: the app's first reads and the first stream attempt
\* start together, so no change lands between them (~pristine). The server
\* queues an event only for a live subscription; otherwise it is lost.
\* No-drop assumption: the server never outruns a live client by more than
\* QueueCap events (the real broker drops events past its 8-slot buffer).
CanChange == mounted /\ ~pristine /\ (link = "open" => qIdx + qVal < QueueCap)
ServerChangesIndex ==
    /\ CanChange
    /\ idxOwed' = TRUE /\ graphOwed' = TRUE
    /\ qIdx' = IF link = "open" THEN qIdx + 1 ELSE qIdx
    /\ flag' = "ok"
    /\ UNCHANGED << mounted, link, pristine, connected, qVal, win, pending, gTimer,
                    gWaitsW, valOwed, idxKnown, graphKnown, gStale, outage >>

ServerChangesValidation ==
    /\ CanChange
    /\ valOwed' = TRUE
    /\ qVal' = IF link = "open" THEN qVal + 1 ELSE qVal
    /\ flag' = "ok"
    /\ UNCHANGED << mounted, link, pristine, connected, qIdx, win, pending, gTimer,
                    gWaitsW, idxOwed, graphOwed, idxKnown, graphKnown, gStale, outage >>

\* ---- bridge handlers -------------------------------------------------------

\* invalidateIndex: inside a window only mark pending; otherwise refetch now,
\* arm the 750 ms window, and arm the graph timer unless one is pending.
ClientGetsIndexEvent ==
    /\ mounted /\ link = "open" /\ qIdx > 0
    /\ qIdx' = qIdx - 1
    /\ graphKnown' = TRUE
    /\ flag' = "ok"
    /\ IF win
       THEN /\ pending' = TRUE
            /\ idxKnown' = TRUE
            /\ gTimer' = (gTimer \/ FixGraphArmsOnEvent)
            /\ gWaitsW' = (gWaitsW \/ (FixGraphArmsOnEvent /\ ~gTimer))
            /\ UNCHANGED << win, idxOwed, valOwed, gStale >>
       ELSE /\ win' = TRUE /\ pending' = FALSE
            /\ idxOwed' = FALSE /\ valOwed' = FALSE /\ idxKnown' = FALSE
            /\ gStale' = TRUE /\ gTimer' = TRUE /\ gWaitsW' = ~gTimer
    /\ UNCHANGED << mounted, link, pristine, connected, qVal, graphOwed, outage >>

\* invalidateValidation: refresh validation queries and status at once.
ClientGetsValidationEvent ==
    /\ mounted /\ link = "open" /\ qVal > 0
    /\ qVal' = qVal - 1
    /\ valOwed' = FALSE
    /\ flag' = "ok"
    /\ UNCHANGED << mounted, link, pristine, connected, qIdx, win, pending, gTimer,
                    gWaitsW, idxOwed, graphOwed, idxKnown, graphKnown, gStale, outage >>

\* closeIndexWindow: with a pending event, refetch and re-arm; else go idle.
IndexWindowCloses ==
    /\ mounted /\ win
    /\ IF pending
       THEN /\ pending' = FALSE /\ win' = TRUE
            /\ idxOwed' = FALSE /\ valOwed' = FALSE /\ idxKnown' = FALSE
            /\ gStale' = (gStale \/ graphKnown)
            /\ LET arm == ~FixGraphArmsOnEvent
               IN /\ gTimer' = (gTimer \/ arm)
                  /\ gWaitsW' = (~gTimer /\ arm)
            /\ flag' = IF idxKnown THEN "ok" ELSE "wastedIndex"
       ELSE /\ win' = FALSE /\ gWaitsW' = FALSE
            /\ flag' = "ok"
            /\ UNCHANGED << pending, idxOwed, valOwed, idxKnown, gStale, gTimer >>
    /\ UNCHANGED << mounted, link, pristine, connected, qIdx, qVal,
                    graphOwed, graphKnown, outage >>

\* The 5 s global graph timer fires and refreshes the global graph.
GraphTimerFires ==
    /\ mounted /\ gTimer /\ ~gWaitsW
    /\ gTimer' = FALSE
    /\ graphOwed' = FALSE /\ graphKnown' = FALSE /\ gStale' = FALSE
    /\ flag' = IF graphKnown THEN "ok" ELSE "wastedGraph"
    /\ UNCHANGED << mounted, link, pristine, connected, qIdx, qVal, win, pending,
                    gWaitsW, idxOwed, valOwed, idxKnown, outage >>

\* Whether the next "open" runs the full refresh.
OpenRefreshesAll == connected \/ (FixOutageBeforeFirstOpen /\ outage)

\* invalidateAfterReconnect on "open": the first open only sets `connected`;
\* later opens clear the graph timer and invalidate every query. The index
\* window and its pending flag are left as they are.
StreamOpens ==
    /\ mounted /\ link = "connecting"
    /\ link' = "open" /\ pristine' = FALSE /\ outage' = FALSE
    /\ connected' = TRUE
    /\ IF OpenRefreshesAll
       THEN /\ gTimer' = FALSE /\ gWaitsW' = FALSE
            /\ idxOwed' = FALSE /\ graphOwed' = FALSE /\ valOwed' = FALSE
            /\ idxKnown' = FALSE /\ graphKnown' = FALSE /\ gStale' = FALSE
            /\ pending' = IF FixReconnectDropsPending THEN FALSE ELSE pending
            /\ flag' = "ok"
       ELSE /\ flag' = IF outage THEN "skippedRefresh" ELSE "ok"
            /\ UNCHANGED << gTimer, gWaitsW, idxOwed, graphOwed, valOwed, idxKnown,
                            graphKnown, gStale, pending >>
    /\ UNCHANGED << mounted, qIdx, qVal, win >>

\* ---- network ---------------------------------------------------------------

\* A network error: queued events are lost and the browser retries the same
\* source (readyState CONNECTING). eventStream ignores it.
StreamBreaks ==
    /\ mounted /\ (link = "open" \/ (link = "connecting" /\ pristine))
    /\ link' = "connecting" /\ qIdx' = 0 /\ qVal' = 0
    /\ outage' = TRUE /\ pristine' = FALSE
    /\ flag' = "ok"
    /\ UNCHANGED << mounted, connected, win, pending, gTimer, gWaitsW, idxOwed,
                    graphOwed, valOwed, idxKnown, graphKnown, gStale >>

\* An HTTP error (a proxy's 502 while the server restarts): the browser closes
\* the source for good and eventStream arms its 3 s reopen timer.
StreamRefused ==
    /\ mounted /\ link = "connecting"
    /\ link' = "down" /\ outage' = TRUE /\ pristine' = FALSE
    /\ flag' = "ok"
    /\ UNCHANGED << mounted, connected, qIdx, qVal, win, pending, gTimer, gWaitsW,
                    idxOwed, graphOwed, valOwed, idxKnown, graphKnown, gStale >>

\* eventStream's 3 s timer opens a new EventSource and the bridge wires it.
ReopenTimerFires ==
    /\ mounted /\ link = "down"
    /\ link' = "connecting"
    /\ flag' = "ok"
    /\ UNCHANGED << mounted, pristine, connected, qIdx, qVal, win, pending, gTimer, gWaitsW,
                    idxOwed, graphOwed, valOwed, idxKnown, graphKnown, gStale, outage >>

\* ---- lifecycle -------------------------------------------------------------

\* Effect cleanup: clear the graph timer and the index window, stop the stream
\* (which clears the reopen timer and closes the current source).
Unmount ==
    /\ mounted
    /\ mounted' = FALSE /\ link' = "stopped"
    /\ gTimer' = FALSE /\ gWaitsW' = FALSE /\ win' = FALSE
    /\ qIdx' = 0 /\ qVal' = 0
    /\ flag' = "ok"
    /\ UNCHANGED << pristine, connected, pending, idxOwed, graphOwed, valOwed,
                    idxKnown, graphKnown, gStale, outage >>

Done == ~mounted /\ UNCHANGED vars

Next ==
    \/ ServerChangesIndex \/ ServerChangesValidation
    \/ ClientGetsIndexEvent \/ ClientGetsValidationEvent
    \/ IndexWindowCloses \/ GraphTimerFires
    \/ StreamOpens \/ StreamBreaks \/ StreamRefused \/ ReopenTimerFires
    \/ Unmount \/ Done

\* Timers fire, queued events arrive, and the server comes back eventually.
Spec ==
    /\ Init /\ [][Next]_vars
    /\ WF_vars(ClientGetsIndexEvent) /\ WF_vars(ClientGetsValidationEvent)
    /\ WF_vars(IndexWindowCloses) /\ WF_vars(GraphTimerFires)
    /\ WF_vars(ReopenTimerFires) /\ SF_vars(StreamOpens)

\* ---- rules -----------------------------------------------------------------

IndexOnItsWay ==
    \/ link = "open" /\ qIdx > 0
    \/ win /\ pending
    \/ link \in {"connecting", "down"} /\ OpenRefreshesAll

\* A received index event is refetched at once or held by an armed window.
IndexEventNeverDropped == mounted /\ idxKnown => win /\ pending

\* Every server index change is refetched, or something will refetch it.
IndexChangeReachesQueries == mounted /\ idxOwed => IndexOnItsWay

\* Every server validation change is refreshed, or something will refresh it.
ValidationChangeReachesQueries ==
    mounted /\ valOwed =>
        \/ link = "open" /\ (qVal > 0 \/ qIdx > 0)
        \/ win /\ pending
        \/ link \in {"connecting", "down"} /\ OpenRefreshesAll

\* Every server index change reaches the global graph, or something will.
GraphChangeReachesGraph == mounted /\ graphOwed => gTimer \/ IndexOnItsWay

\* After an index refetch that carried news the graph lacks, the graph timer
\* is running, armed at that refetch or earlier. It is never re-armed while
\* pending, so the graph refreshes within 5 s of that refetch.
GraphTimerRunsWhileBehind == mounted /\ gStale => gTimer

\* A stream outage the client saw ends in a full refresh when the stream opens.
OutageEndsInFullRefresh == flag # "skippedRefresh"

\* Every index refetch covers an index event the client got after the last one.
NoRedundantIndexRefetch == flag # "wastedIndex"

\* Every graph refresh covers an index event the client got after the last one.
NoRedundantGraphRefresh == flag # "wastedGraph"

\* Unmounting leaves no timer and no open stream.
UnmountLeavesNoTimer == ~mounted => ~win /\ ~gTimer /\ link = "stopped"

\* Liveness: under fairness, each change is eventually refetched.
IndexChangeEventuallyRefetched == [](idxOwed => <>(~idxOwed \/ ~mounted))
GraphChangeEventuallyRefreshed == [](graphOwed => <>(~graphOwed \/ ~mounted))
====
