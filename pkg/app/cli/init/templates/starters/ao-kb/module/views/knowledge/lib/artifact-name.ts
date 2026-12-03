/** An artifact's display name. AO writes "Not written yet" as a placeholder deliverable's
 * headline, so the name, not the headline, titles an artifact. Pure so `node --test` can import it.
 * site/data.tsx `label` uses it too, so every page titles artifacts the same way. */
type Named = { path: string; name?: string | null; headline?: string | null; ref?: unknown };

export const notWritten = (r: Named) => r.headline === "Not written yet";

/** A folder's README is typed as an artifact but is not a deliverable. */
export const folderNote = (r: Named) => /(^|\/)README\.md$/i.test(r.path) && !r.name;

/** `ecosystem-map.md` → `Ecosystem map`. */
const words = (s: string) => {
  const w = s.replace(/\.md$/i, "").replace(/[-_]+/g, " ").trim();
  return w.charAt(0).toUpperCase() + w.slice(1);
};

/** The authored name (put in words when AO wrote it as a slug), else the file name in words. */
export function artifactName(r: Named) {
  const n = r.name?.trim();
  if (n) return /\s/.test(n) || !/[-_]/.test(n) ? n : words(n);
  return words(r.path.split("/").pop() ?? r.path);
}

/** `label` with artifacts by name. */
export const withArtifactNames =
  <T extends Named>(label: (r: T) => string) =>
  (r: T) =>
    (r.ref as { typeName?: string } | undefined)?.typeName === "Artifact"
      ? artifactName(r)
      : label(r);
