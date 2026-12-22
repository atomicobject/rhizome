// The record a collection has open rides on the workspace URL as the view
// param `record`, so Back, a copied link, and a restored tab return to it.
import { useEffect, useMemo, useRef } from "react";

import { publicWorkspaceRef } from "../api/client";
import type { ViewTableRow } from "../api/types";
import { notifyLocationChange } from "../components/locationStore";
import type { RecordLocation } from "../components/useCollectionSelection";
import { buildNoteWebHref } from "../lib/content";

const RECORD_PARAM = "record";

/** The record a location's view params name. */
export function recordFromViewParams(viewParams: string | null | undefined) {
  return new URLSearchParams(viewParams ?? "").get(RECORD_PARAM) || null;
}

/** `href` with `record` open, or with none. */
export function withRecord(href: string, record: string | null) {
  const url = new URL(href, window.location.origin);

  if (record) url.searchParams.set(RECORD_PARAM, record);
  else url.searchParams.delete(RECORD_PARAM);

  return `${url.pathname}${url.search}${url.hash}`;
}

/** A link to a list's record in full, without the one the list has open. */
export const recordHref = (row: ViewTableRow) =>
  withRecord(buildNoteWebHref(publicWorkspaceRef(row.ref)), null);

/** Reads the open record from the page's view params, and writes it back to the URL. */
export function useRecordLocation(
  viewParams: string | null | undefined,
  active: boolean,
): RecordLocation {
  const record = recordFromViewParams(viewParams);
  const showing = useRef(active);

  useEffect(() => {
    showing.current = active;
  }, [active]);

  return useMemo(
    () => ({
      record,
      onRecordChange: (id, { replace }) => {
        // A held key reports late; by then the URL may be another tab's.
        if (!showing.current) return;
        const next = withRecord(window.location.href, id);

        if (replace) window.history.replaceState(window.history.state, "", next);
        else window.history.pushState({}, "", next);
        notifyLocationChange();
      },
    }),
    [record],
  );
}
