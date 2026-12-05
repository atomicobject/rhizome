// Product scope shared by the agent scripts: which products Rhizome's AO KB projection
// admits, and whether it covers the scope an AO call uses. AO's own resolver
// (kb_query.py / _kbcore.py) stays the authority on the AO side; callers pass its result.
import { readFile, readdir } from 'node:fs/promises';
import { join, relative, sep } from 'node:path';

const readJSON = async path => {
  try { return JSON.parse(await readFile(path, 'utf8')); } catch { return null; }
};

const frontmatterValue = (text, key) =>
  text.match(new RegExp(`^${key}:[ \\t]*['"]?([\\w.-]+)`, 'm'))?.[1];

function parseProducts(vault) {
  const fm = vault.match(/^---\r?\n([\s\S]*?)\r?\n---/)?.[1] ?? '';
  if (!fm) return [];
  const strip = s => s.replace(/\s+#.*$/, '').trim().replace(/^(['"])(.*)\1$/, '$2');
  const inline = fm.match(/^products:[ \t]*([^\r\n]*)/m)?.[1]?.trim();
  if (inline) {
    if (!inline.startsWith('[') || !inline.endsWith(']')) return [];
    return inline.slice(1, -1).split(',').map(strip).filter(Boolean);
  }
  const block = fm.match(/^products:[ \t]*\r?\n((?:[ \t]*-[^\r\n]*(?:\r?\n|$))*)/m)?.[1] ?? '';
  return block.split(/\r?\n/).filter(s => s.trim()).map(s => strip(s.replace(/^\s*-\s*/, ''))).filter(Boolean);
}

/** Rhizome's projection: single, shared multi-flat, or one marked product. */
export async function projectionScope(root = process.cwd()) {
  const bindings = join(root, '.rhizome/modules/ao-kb/bindings');
  const [selection, knowledge] = await Promise.all([
    readJSON(join(bindings, 'selection.json')),
    readJSON(join(bindings, 'knowledge-manifest.json')),
  ]);
  const vault = await readFile(join(root, '.kb/config/vault.md'), 'utf8').catch(() => '');
  const native = selection?.mode === 'native';
  const mode = selection?.mode ?? (vault ? 'toolkit' : 'unconfigured');
  const productMode = native ? 'single' : (frontmatterValue(vault, 'productMode') ?? 'single');
  const schemaVersion = native ? null : Number(frontmatterValue(vault, 'schemaVersion') ?? 8);
  const markedRoots = await readdir(join(root, 'products'), { withFileTypes: true })
    .then(entries => entries.filter(e => e.isDirectory()).map(e => e.name))
    .catch(() => []);
  const selected = native ? null : (selection?.product ?? null);
  const kind = selected ? 'marked-product' : productMode === 'single' ? 'single' : 'shared';
  const vaultProducts = native ? [] : parseProducts(vault);
  const registeredProducts = vaultProducts.length ? vaultProducts : (knowledge?.context?.products ?? []);
  return {
    kind,
    mode,
    productMode,
    schemaVersion,
    products: selected ? [selected] : (knowledge?.context?.products ?? []),
    registeredProducts,
    markedProductRoots: markedRoots,
    knowledgeManifestStatus: knowledge?.status ?? 'missing',
  };
}

/** How much of the AO call's scope (null = account-wide) Rhizome's projection covers. */
export function coverage(scope, aoProducts) {
  if (scope.kind === 'single') return { status: 'covered', uncovered: [] };
  if (scope.kind === 'shared') {
    if (!aoProducts) return { status: 'covered', uncovered: [] };
    const uncovered = aoProducts.filter(p => !scope.products.includes(p));
    return { status: uncovered.length === 0 ? 'covered' : uncovered.length < aoProducts.length ? 'partly covered' : 'not covered', uncovered };
  }
  // A marked product projection admits one product's knowledge and model.
  if (!aoProducts) return { status: 'partly covered', uncovered: ['(other products in the account)'] };
  const uncovered = aoProducts.filter(p => !scope.products.includes(p));
  return { status: uncovered.length === 0 ? 'covered' : uncovered.length < aoProducts.length ? 'partly covered' : 'not covered', uncovered };
}

/**
 * Whether a record's `products` value reaches the AO call's products.
 * Knowledge notes: missing, null, "", or [] (how GraphQL returns a missing list) means shared.
 * Account model rows: missing means no product (AO's account membership rule).
 */
export function reaches(products, aoProducts, { missingIsShared }) {
  if (!aoProducts) return true;
  // GraphQL returns a missing list as [], so an empty list counts as missing.
  const missing = products == null || products === '' || (Array.isArray(products) && !products.length);
  if (missing) return missingIsShared;
  const list = Array.isArray(products) ? products : [products];
  return list.includes('*') || list.some(p => aoProducts.includes(p));
}

// Match the knowledge compiler's owned folders before reading shared-note tags.
export function knowledgeProductTags(path, tagged, products = []) {
  const [root, folder, child, ...rest] = (path ?? '').split('/');
  if (root === 'products' && folder && child) return [folder];
  if (!folder || !child || !['assertions', 'sources', 'concepts', 'artifacts'].includes(root)) return tagged;
  if (products.includes(folder)) return [folder];
  if (root === 'artifacts' && rest.length && !folder.startsWith('_') && products.includes(child)) return [child];
  return tagged;
}

/**
 * Whether a model record's effective product tags reach the AO call's products, by the binding
 * compiler's admission. A marked projection holds only the selected product's records: the
 * compiler admits product-origin rows by their place under its root, untagged, and account-origin
 * rows tagged with it or `*` (a child through its container), so every record there reaches it
 * and `coverage` names what the projection leaves out. A single-product KB has one product. A
 * shared projection admits every row, so AO's account membership scopes each: a tag naming a
 * requested product or `*`; an untagged row reaches none.
 */
export function modelReaches(products, scope, aoProducts) {
  if (scope.kind !== 'shared') return true;
  return reaches(products?.length ? products : null, aoProducts, { missingIsShared: false });
}

export const modelRefKey = ref => ref.fragment ? `${ref.notePath}#${ref.fragment}` : ref.notePath;
export const modelParent = row => {
  const parent = row.workspace?.parentRef;
  return parent?.typeName?.startsWith('AOKBModel_') ? modelRefKey(parent) : null;
};

/** A contained row inherits its outer model record's product tags. An unread container leaves
 * membership unknown (undefined); an authored row with no product tags has a known empty list. */
export function modelProductTags(row, rows) {
  const parent = modelParent(row);
  if (parent) {
    const container = rows.get(parent);
    return container ? modelProductTags(container, rows) : undefined;
  }
  return row.aoProductTags ?? row.v_products ?? row.workspace?.fields?.find(f => f.name === 'aoProductTags' || f.name === 'v_products')?.values ?? [];
}

/** AO's own session-product hints, reported only where AO reads them (accounts with product roots). */
export async function aoEnvironmentHints(scope, root = process.cwd()) {
  if (scope.markedProductRoots.length === 0) return null;
  const local = await readFile(join(root, '.kb/local.yaml'), 'utf8').catch(() => '');
  const rel = relative(root, process.cwd()).split(sep);
  return {
    KB_PRODUCT: process.env.KB_PRODUCT ?? null,
    localYamlProduct: frontmatterValue(local, 'product') ?? null,
    cwdProduct: rel[0] === 'products' && rel[1] ? rel[1] : null,
  };
}

/**
 * Resolves the effective product filter (`selectedProduct` + `selectedProducts`) for read scripts.
 * Preserves single-product `selectedProduct` for compatibility while retaining multi-product
 * `selectedProducts` when `aoProducts` (or `products`) lists multiple slugs so other products stay excluded.
 */
export function resolveReadScope(scope, args = {}) {
  const rawAo = args?.aoProducts;
  const parsedAo = Array.isArray(rawAo)
    ? [...new Set(rawAo.map((p) => String(p ?? '').trim()).filter(Boolean))]
    : typeof rawAo === 'string' && rawAo.trim()
      ? [rawAo.trim()]
      : null;
  const aoProducts = parsedAo && parsedAo.length > 0 ? parsedAo : null;
  const covered = coverage(scope, aoProducts);
  const registeredProducts = scope.registeredProducts?.length ? scope.registeredProducts : scope.products;

  let selectedProducts = null;
  if (typeof args?.product === 'string' && args.product.trim() && args.product.trim() !== '*') {
    selectedProducts = [args.product.trim()];
  } else if (Array.isArray(args?.products) && args.products.length > 0) {
    const clean = [...new Set(args.products.map((p) => String(p ?? '').trim()).filter(Boolean))];
    selectedProducts = clean.includes('*') ? null : clean.length > 0 ? clean : null;
  } else if (scope.kind === 'marked-product') {
    const marked = (scope.products ?? []).filter(Boolean);
    selectedProducts = marked.length > 0 ? marked : null;
  } else if (aoProducts && !aoProducts.includes('*')) {
    selectedProducts = aoProducts;
  }

  const selectedProduct = selectedProducts && selectedProducts.length === 1 ? selectedProducts[0] : null;
  return {
    aoProducts,
    coverage: covered,
    registeredProducts,
    selectedProduct,
    selectedProducts,
  };
}
