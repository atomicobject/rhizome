/** Dedicated sections for the people and screen kinds: screens, users, non-users, apps, flows. */
import { entries, scalars } from "../lib/model.ts";
import { findByKey, namedBy, targets, val, vals } from "./data.ts";
import { Items, RecLink, Row, Text } from "./shared.tsx";
import type { Ctx } from "./shared.tsx";
import { Code, Contract, T, entry, text } from "./kind-parts.tsx";

export function Screen({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const value = own.source?.value;
  const app = targets(index, own, "app")[0];
  const users = app ? targets(index, app, "users") : [];
  const access = entries(entry(value, "access"));
  const regions = entry(value, "regions")?.items ?? [];
  const actions = entry(value, "actions")?.items ?? [];
  const screenOf = (key: string) => findByKey(index, T.screen, key);
  return (
    <Contract
      title="Screen"
      caption="Where it lives, who uses it, what it shows, and where its actions lead."
    >
      <Row label="App and route">
        {app ? <RecLink rec={app} /> : <span className="ak-r-none">No app</span>}{" "}
        <Code>{val(own, "route")}</Code>
      </Row>
      <Row label="Who uses it">
        <Items
          recs={users}
          aside={(r) => {
            const level = access.find((a) => findByKey(index, T.user, a.key)?.key === r.key);
            return level ? `${scalars(level.value).join(", ")} access` : "no access recorded";
          }}
          note={(r) => val(r, "where")}
        />
      </Row>
      <Row label="Regions">
        {regions.length ? (
          <ul className="ak-r-items">
            {regions.map((region, i) => {
              const components = entries(entry(region, "components"));
              return (
                <li key={i} className="ak-r-item">
                  <span className="ak-r-item-main">
                    <b>{text(region, "name")}</b>{" "}
                    {components.map((c, j) => {
                      const rec = findByKey(index, T.component, c.key);
                      return (
                        <span key={c.key}>
                          {j > 0 && ", "}
                          {rec ? <RecLink rec={rec} /> : <Code>{c.key}</Code>}
                          {scalars(c.value).length > 0 && (
                            <span className="ak-r-kind"> ({scalars(c.value).join(", ")})</span>
                          )}
                        </span>
                      );
                    })}
                  </span>
                  <span className="ak-r-item-aside">{text(region, "roles")}</span>
                </li>
              );
            })}
          </ul>
        ) : (
          <span className="ak-r-none">None recorded</span>
        )}
      </Row>
      <Row label="Actions">
        {actions.length ? (
          <ul className="ak-r-items">
            {actions.map((action, i) => {
              const to = text(action, "to");
              const target = to ? screenOf(to) : undefined;
              const moves = scalars(entry(action, "moves"));
              return (
                <li key={i} className="ak-r-item">
                  <span className="ak-r-item-main">
                    {text(action, "name")}
                    {to && (
                      <>
                        {" → "}
                        {target?.key === own.key ? (
                          "stays here"
                        ) : target ? (
                          <RecLink rec={target} />
                        ) : (
                          <Code>{to}</Code>
                        )}
                      </>
                    )}
                  </span>
                  <span className="ak-r-item-aside">{text(action, "roles")}</span>
                  {moves.length > 0 && (
                    <span className="ak-r-item-note">
                      moves {moves.join(", ").replace(/>/g, " → ")}
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
        ) : (
          <span className="ak-r-none">None recorded</span>
        )}
      </Row>
      <Row label="Permitted actions">
        <Items
          recs={namedBy(index, own.key, "screens", T.action)}
          aside={(r) => vals(r, "roles").join(", ")}
        />
      </Row>
      <Row label="Flows through it">
        <Items
          recs={namedBy(index, own.key, "screens", T.flow)}
          aside={(r) => targets(index, r, "user")[0]?.title}
          note={(r) => val(r, "trigger")}
        />
      </Row>
    </Contract>
  );
}

export function User({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const apps = namedBy(index, own.key, "users", T.app);
  const screens = apps.flatMap((a) => namedBy(index, a.key, "app", T.screen));
  return (
    <Contract
      title="User"
      caption="Who they are, the apps and screens they use, and the flows they run."
    >
      <Row label="Persona">
        <Items recs={targets(index, own, "persona")} />
      </Row>
      <Row label="Works in">{val(own, "where")}</Row>
      {targets(index, own, "org").length > 0 && (
        <Row label="Organization">
          <Items recs={targets(index, own, "org")} />
        </Row>
      )}
      <Row label="Apps">
        <Items recs={apps} note={(r) => val(r, "note")} />
      </Row>
      <Row label="Screens">
        <Items
          recs={screens}
          aside={(r) => targets(index, r, "app")[0]?.title}
          note={(r) => val(r, "route")}
        />
      </Row>
      <Row label="Flows">
        <Items recs={namedBy(index, own.key, "user", T.flow)} note={(r) => val(r, "trigger")} />
      </Row>
    </Contract>
  );
}

export function NonUser({ ctx }: { ctx: Ctx }) {
  return (
    <Contract title="Non-user" caption="An actor that does not sign in.">
      <Row label="What">{val(ctx.own, "what")}</Row>
      <Row label="Why not a user">{val(ctx.own, "why")}</Row>
    </Contract>
  );
}

export function App({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  return (
    <Contract title="App" caption="Who it serves and the screens it is made of.">
      <Row label="Users">
        <Items recs={targets(index, own, "users")} note={(r) => val(r, "where")} />
      </Row>
      <Row label="Screens">
        <Items recs={namedBy(index, own.key, "app", T.screen)} note={(r) => val(r, "route")} />
      </Row>
      {targets(index, own, "template").length > 0 && (
        <Row label="Template">
          <Items recs={targets(index, own, "template")} />
        </Row>
      )}
    </Contract>
  );
}

export function Flow({ ctx }: { ctx: Ctx }) {
  const { own, index } = ctx;
  const t = (path: string) => targets(index, own, path);
  return (
    <Contract
      title="Use case"
      caption="Who runs it, what starts it, the screens it passes through, and what it changes."
    >
      <Row label="User">
        <Items recs={t("user")} note={(r) => val(r, "where")} />
      </Row>
      <Row label="Starts when">{val(own, "trigger")}</Row>
      {val(own, "steps") && (
        <Row label="Steps">
          <Text value={val(own, "steps")} />
        </Row>
      )}
      <Row label="Screens, in order">
        <Items recs={t("screens")} note={(r) => val(r, "route")} />
      </Row>
      <Row label="Statuses it moves">
        {vals(own, "moves").length ? (
          vals(own, "moves").join(", ").replace(/>/g, " → ")
        ) : (
          <Items recs={t("statuses")} />
        )}
      </Row>
      <Row label="Governed by">
        <Items
          recs={t("governed_by")}
          aside={(r) => ctx.label(r.typeName)}
          note={(r) => val(r, "statement") ?? val(r, "short")}
        />
      </Row>
      {t("next").length > 0 && (
        <Row label="Leads to">
          <Items recs={t("next")} />
        </Row>
      )}
    </Contract>
  );
}
