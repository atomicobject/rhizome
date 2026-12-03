import { Section } from "@rhizome/kit";
import { inProduct } from "./lib/decisions.ts";
import { RecordTitle } from "./site/data.tsx";
import { ClaimLink, day } from "./delivery-parts.tsx";
import type { K } from "./delivery-parts.tsx";

// ---- What the scope source puts in and out
export function SourceScope({ k }: { k: K }) {
  const { d, product } = k;
  const productsOf = new Map(
    d.claims.map((c) => [
      c.path.split("/").pop()!.replace(/\.md$/, ""),
      c.products,
    ]),
  );
  const bullets = (d.source?.bullets ?? []).filter(
    (b) =>
      !b.claims.length || b.claims.some((slug) => inProduct(productsOf.get(slug) ?? [], product)),
  );
  const cited = new Set(bullets.flatMap((b) => b.claims));
  const never = d.claims
    .filter((c) => c.horizon === "never" && inProduct(c.products, product))
    .filter((c) => !cited.has(c.path.split("/").pop()!.replace(/\.md$/, "")));
  const into = bullets.filter((b) => !b.out),
    out = bullets.filter((b) => b.out);
  const from = d.source && (
    <>
      From <RecordTitle site={k.site} path={d.source.path} className="ak-prose-link" />
      {d.source.date && `, dated ${day(d.source.date)}`}.
    </>
  );
  const claimsOf = (slugs: string[]) =>
    slugs.length > 0 && (
      <span className="ak-d-sub ak-d-list">
        Claim
        {slugs.map((slug) => (
          <ClaimLink key={slug} k={k} slug={slug} />
        ))}
      </span>
    );
  const outCount = out.reduce((n, b) => n + b.items.length, 0) + never.length;
  if (!d.source && !never.length) return null;
  return (
    <div className="ak-dl-cols">
      {d.source && (
        <Section
          title="In the scope of record"
          count={into.length}
          caption={<>{from} Each line ends in the claim that records it.</>}
          empty={into.length ? undefined : "The source lists nothing for this product."}
        >
          {() => (
            <ul className="ak-dl-plain">
              {into.map((b) => (
                <li key={b.text}>
                  {b.label && <span className="ak-d-b">{b.label}: </span>}
                  {b.text}
                  {claimsOf(b.claims)}
                </li>
              ))}
            </ul>
          )}
        </Section>
      )}
      <Section
        title="Not included"
        count={outCount}
        caption={
          d.source
            ? "What the same source leaves out, and any claim a source places at horizon never."
            : "Claims a source places at horizon never."
        }
        empty={outCount ? undefined : "Nothing is recorded as out of scope for this product."}
      >
        {() => (
          <ul className="ak-dl-plain">
            {out.flatMap((b) => [
              ...b.items.map((item) => <li key={item}>{item}</li>),
              <li key={`${b.text}:claims`}>{claimsOf(b.claims)}</li>,
            ])}
            {never.map((c) => (
              <li key={c.path}>
                <RecordTitle site={k.site} path={c.path} />
              </li>
            ))}
          </ul>
        )}
      </Section>
    </div>
  );
}
