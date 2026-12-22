/** What the people and screen kinds say about themselves: screens, users, non-users, apps, flows. */
import { Leaf, LeafItem } from "@rhizome/kit";
import { entries, scalars } from "../lib/model.ts";
import { findByKey, namedBy, targets, val, vals } from "./data.ts";
import type { Rec } from "./data.ts";
import { T, entry, join, namesOf, part, text } from "./kind-parts.tsx";
import type { Ctx, KindSays } from "./kind-parts.tsx";
import { RecLink } from "./shared.tsx";

export function screen({ own, index, label }: Ctx): KindSays {
  const value = own.source?.value;
  const home = targets(index, own, "app")[0];
  const access = entries(entry(value, "access"));
  const regions = entry(value, "regions")?.items ?? [];
  const actions = entry(value, "actions")?.items ?? [];
  const kind = (r: Rec) => label(r.typeName);
  /** A region's or action's roles are user codes. */
  const people = (item: typeof value) => namesOf(index, scalars(entry(item, "roles")));
  return {
    missing: home ? [] : ["It belongs to no app."],
    facts: [
      { label: "App", value: home && <RecLink rec={home} /> },
      { label: "Route", value: val(own, "route") && <code>{val(own, "route")}</code> },
    ],
    parts: [
      part("users", "Who uses it", home ? targets(index, home, "users") : [], {
        what: (r) => {
          const level = access.find((a) => findByKey(index, T.user, a.key)?.key === r.key);
          return level ? `${scalars(level.value).join(", ")} access` : "No access recorded";
        },
        detail: (r) => val(r, "where"),
      }),
      {
        id: "regions",
        title: "What it shows",
        rows: regions.map((region, i) => {
          const components = entries(entry(region, "components")).map((c) => ({
            key: c.key,
            rec: findByKey(index, T.component, c.key),
            as: scalars(c.value).join(", "),
          }));
          const name = text(region, "name") || scalars(region).join(", ") || `Region ${i + 1}`;
          return {
            id: `region:${i}`,
            title: name,
            what: "Region",
            state: people(region),
            detail: components.map((c) => c.rec?.title ?? c.key).join(", "),
            leaf: () => (
              <Leaf
                kind={`Region of ${own.title}`}
                title={name}
                facts={[
                  { label: "Shown to", value: people(region) },
                  {
                    label: "Made of",
                    count: components.length,
                    value: components.length > 0 && (
                      <ul>
                        {components.map((c) => (
                          <LeafItem key={c.key} note={c.as}>
                            {c.rec ? (
                              <RecLink rec={c.rec} />
                            ) : (
                              <code className="ak-key">{c.key}</code>
                            )}
                          </LeafItem>
                        ))}
                      </ul>
                    ),
                  },
                ]}
              />
            ),
          };
        }),
      },
      {
        id: "actions",
        title: "What it lets people do",
        rows: actions.map((action, i) => {
          const to = text(action, "to");
          const target = to ? findByKey(index, T.screen, to) : undefined;
          const moves = scalars(entry(action, "moves")).map((m) => m.replace(/>/g, " to "));
          const lands =
            to && (target?.key === own.key ? "Stays here" : `Opens ${target?.title ?? to}`);
          const name = text(action, "name") || scalars(action).join(", ") || `Action ${i + 1}`;
          return {
            id: `action:${i}`,
            title: name,
            what: lands,
            state: people(action),
            detail: moves.length ? `Moves ${moves.join(", ")}` : undefined,
            leaf: () => (
              <Leaf
                kind={`Action on ${own.title}`}
                title={name}
                facts={[
                  { label: "Open to", value: people(action) },
                  {
                    label: "Leads to",
                    value:
                      target && target.key !== own.key ? (
                        <RecLink rec={target} />
                      ) : (
                        lands || undefined
                      ),
                  },
                  { label: "Moves", count: moves.length, value: moves.join(", ") },
                ]}
              />
            ),
          };
        }),
      },
      part("permitted", "Permitted actions", namedBy(index, own.key, "screens", T.action), {
        what: kind,
        detail: (r) => vals(r, "roles").length > 0 && `By ${namesOf(index, vals(r, "roles"))}`,
      }),
      part("flows", "Use cases that pass through it", namedBy(index, own.key, "screens", T.flow), {
        what: (r) => targets(index, r, "user")[0]?.title,
        detail: (r) => val(r, "trigger"),
      }),
    ],
  };
}

export function user({ own, index, label }: Ctx): KindSays {
  const apps = namedBy(index, own.key, "users", T.app);
  const kind = (r: Rec) => label(r.typeName);
  return {
    facts: [{ label: "Works in", wide: true, value: val(own, "where") }],
    parts: [
      part(
        "persona",
        "Who they are",
        [...targets(index, own, "persona"), ...targets(index, own, "org")],
        { what: kind },
      ),
      part("apps", "Apps they use", apps, { what: kind, detail: (r) => val(r, "note") }),
      part(
        "screens",
        "Screens they use",
        apps.flatMap((a) => namedBy(index, a.key, "app", T.screen)),
        {
          what: (r) => targets(index, r, "app")[0]?.title,
          detail: (r) => val(r, "route"),
        },
      ),
      part("flows", "What they do", namedBy(index, own.key, "user", T.flow), {
        what: kind,
        detail: (r) => val(r, "trigger"),
      }),
    ],
  };
}

export const nonUser = ({ own }: Ctx): KindSays => ({
  facts: [
    { label: "What", wide: true, value: val(own, "what") },
    { label: "Why not a user", wide: true, value: val(own, "why") },
  ],
  parts: [],
});

export function app({ own, index, label }: Ctx): KindSays {
  const kind = (r: Rec) => label(r.typeName);
  return {
    parts: [
      part("users", "Who it serves", targets(index, own, "users"), {
        what: kind,
        detail: (r) => val(r, "where"),
      }),
      part("screens", "Its screens", namedBy(index, own.key, "app", T.screen), {
        what: kind,
        detail: (r) => val(r, "route"),
      }),
      part("template", "Its template", targets(index, own, "template"), { what: kind }),
    ],
  };
}

export function flow({ own, index, label }: Ctx): KindSays {
  const t = (path: string) => targets(index, own, path);
  const kind = (r: Rec) => label(r.typeName);
  const moves = vals(own, "moves").map((m) => m.replace(/>/g, " to "));
  const screens = part("screens", "The screens it passes through, in order", t("screens"), {
    what: kind,
    detail: (r) => val(r, "route"),
  });
  return {
    facts: [
      { label: "Starts when", wide: true, value: val(own, "trigger") },
      { label: "Moves", wide: true, value: moves.join(", ") },
      { label: "Steps", wide: true, value: val(own, "steps") },
    ],
    parts: [
      part("user", "Who runs it", t("user"), { what: kind, detail: (r) => val(r, "where") }),
      {
        ...screens,
        rows: screens.rows.map((r, i) => ({ ...r, state: `${i + 1} of ${screens.rows.length}` })),
      },
      part("statuses", "Statuses it moves", moves.length ? [] : t("statuses"), { what: kind }),
      part("governed", "What governs it", t("governed_by"), {
        what: kind,
        detail: (r) => val(r, "statement") ?? val(r, "short"),
      }),
      part("next", "What it leads to", t("next"), {
        what: kind,
        detail: (r) => join(val(r, "trigger")),
      }),
    ],
  };
}
