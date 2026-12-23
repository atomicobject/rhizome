// Product scope shared by the KB agent read scripts: which products Rhizome's KB projection
// admits and how requested `kbProducts` / `products` / `product` filters narrow results.
import { readFile, readdir } from 'node:fs/promises';
import { join, relative, sep } from 'node:path';

const frontmatterValue = (text, key) =>
  text.match(new RegExp(`^${key}:[ \\t]*['"]?([\\w.-]+)`, 'm'))?.[1];

function parseProducts(vault) {
  const fm = vault.match(/^\uFEFF?---\r?\n([\s\S]*?)\r?\n(?:---|\.\.\.)/)?.[1] ?? '';
  if (!fm) return [];
  const strip = (s) => s.replace(/\s+#.*$/, '').trim().replace(/^(['"])(.*)\1$/, '$2');
  const inline = fm.match(/^products:[ \t]*([^\r\n]*)/m)?.[1]?.replace(/(^|\s+)#.*$/, '').trim();
  if (inline) {
    if (!inline.startsWith('[') || !inline.endsWith(']')) return [];
    return inline.slice(1, -1).split(',').map(strip).filter(Boolean);
  }
  const block = fm.match(/^products:[ \t]*(?:#[^\r\n]*)?\r?\n((?:[ \t]*[-#][^\r\n]*(?:\r?\n|$))*)/m)?.[1] ?? '';
  return block
    .split(/\r?\n/)
    .filter((s) => /^\s*-/.test(s))
    .map((s) => strip(s.replace(/^\s*-\s*/, '')))
    .filter(Boolean);
}

/** Standalone Rhizome KB projection scope: single-product or multi-product shared vault. */
export async function projectionScope(root = process.cwd()) {
  const vault = await readFile(join(root, '.kb/config/vault.md'), 'utf8').catch(() => '');
  const markedRoots = await readdir(join(root, 'products'), { withFileTypes: true })
    .then((entries) => entries.filter((e) => !e.isSymbolicLink() && e.isDirectory()).map((e) => e.name).sort())
    .catch(() => []);
  const vaultProducts = parseProducts(vault);
  const registeredProducts = [...new Set([...vaultProducts, ...markedRoots])].sort();
  const hasMultiple = registeredProducts.length > 0 || markedRoots.length > 0;
  const kind = hasMultiple ? 'shared' : 'single';
  const productMode = hasMultiple ? (frontmatterValue(vault, 'productMode') ?? 'multi') : 'single';
  return {
    kind,
    mode: 'native',
    productMode,
    products: registeredProducts,
    registeredProducts,
    markedProductRoots: markedRoots,
  };
}

/** How much of the requested product scope (null = account-wide) Rhizome's projection covers. */
export function coverage(scope, kbProducts) {
  if (scope.kind === 'single') return { status: 'covered', uncovered: [] };
  if (scope.kind === 'shared') {
    if (!kbProducts) return { status: 'covered', uncovered: [] };
    const known = scope.products ?? [];
    if (known.length === 0) return { status: 'covered', uncovered: [] };
    const uncovered = kbProducts.filter((p) => !known.includes(p));
    return {
      status:
        uncovered.length === 0
          ? 'covered'
          : uncovered.length < kbProducts.length
            ? 'partly covered'
            : 'not covered',
      uncovered,
    };
  }
  if (!kbProducts) return { status: 'partly covered', uncovered: ['(other products in the account)'] };
  const uncovered = kbProducts.filter((p) => !(scope.products ?? []).includes(p));
  return {
    status:
      uncovered.length === 0
        ? 'covered'
        : uncovered.length < kbProducts.length
          ? 'partly covered'
          : 'not covered',
    uncovered,
  };
}

/**
 * Whether a record's `products` value reaches the requested products.
 * Knowledge notes: missing, null, "", or [] means shared.
 */
export function reaches(products, kbProducts, { missingIsShared }) {
  if (!kbProducts) return true;
  const missing = products == null || products === '' || (Array.isArray(products) && !products.length);
  if (missing) return missingIsShared;
  const list = Array.isArray(products) ? products : [products];
  return list.includes('*') || list.some((p) => kbProducts.includes(p));
}

// Match owned product folders before reading shared-note tags.
export function knowledgeProductTags(path, tagged, products = []) {
  const [root, folder, child, ...rest] = (path ?? '').split('/');
  if (root === 'products' && folder && child) return [folder];
  if (!folder || !child || !['assertions', 'sources', 'concepts', 'artifacts', 'model'].includes(root)) return tagged;
  if (products.includes(folder)) return [folder];
  if (root === 'artifacts' && rest.length && !folder.startsWith('_') && products.includes(child)) return [child];
  return tagged;
}

export function modelReaches(products, scope, kbProducts) {
  if (scope.kind !== 'shared') return true;
  return reaches(products?.length ? products : null, kbProducts, { missingIsShared: false });
}

export const modelRefKey = (ref) => (ref.fragment ? `${ref.notePath}#${ref.fragment}` : ref.notePath);
export const modelParent = (row) => {
  const parent = row.workspace?.parentRef;
  return parent?.typeName?.startsWith('AOKBModel_') ? modelRefKey(parent) : null;
};

export function modelProductTags(row, rows) {
  const parent = modelParent(row);
  if (parent) {
    const container = rows.get(parent);
    return container ? modelProductTags(container, rows) : undefined;
  }
  return (
    row.products ??
    row.kbProductTags ??
    row.aoProductTags ??
    row.v_products ??
    row.workspace?.fields?.find((f) => ['products', 'kbProductTags', 'aoProductTags', 'v_products'].includes(f.name))
      ?.values ??
    []
  );
}

/** Optional session-product hints where a repository uses `products/*` roots. */
export async function kbEnvironmentHints(scope, root = process.cwd()) {
  if ((scope.markedProductRoots ?? []).length === 0) return null;
  const local = await readFile(join(root, '.kb/local.yaml'), 'utf8').catch(() => '');
  const rel = relative(root, process.cwd()).split(sep);
  return {
    KB_PRODUCT: process.env.KB_PRODUCT ?? null,
    localYamlProduct: frontmatterValue(local, 'product') ?? null,
    cwdProduct: rel[0] === 'products' && rel[1] ? rel[1] : null,
  };
}

export const aoEnvironmentHints = kbEnvironmentHints;

/**
 * Resolves the effective product filter (`selectedProduct` + `selectedProducts`) for read scripts.
 * Accepts `kbProducts` as primary input key with fallback to `products` / `aoProducts`.
 */
export function resolveReadScope(scope, args = {}) {
  const rawProducts = args?.kbProducts ?? args?.products ?? args?.aoProducts;
  const parsedList = Array.isArray(rawProducts)
    ? [...new Set(rawProducts.map((p) => String(p ?? '').trim()).filter(Boolean))]
    : typeof rawProducts === 'string' && rawProducts.trim()
      ? [rawProducts.trim()]
      : null;
  const kbProducts = parsedList && parsedList.length > 0 ? parsedList : null;
  const covered = coverage(scope, kbProducts);
  const registeredProducts = scope.registeredProducts?.length ? scope.registeredProducts : scope.products;

  let selectedProducts = null;
  if (typeof args?.product === 'string' && args.product.trim() && args.product.trim() !== '*') {
    selectedProducts = [args.product.trim()];
  } else if (kbProducts && !kbProducts.includes('*')) {
    selectedProducts = kbProducts;
  } else if (scope.kind === 'marked-product') {
    const marked = (scope.products ?? []).filter(Boolean);
    selectedProducts = marked.length > 0 ? marked : null;
  }

  const selectedProduct = selectedProducts && selectedProducts.length === 1 ? selectedProducts[0] : null;
  return {
    kbProducts,
    aoProducts: kbProducts,
    coverage: covered,
    registeredProducts,
    selectedProduct,
    selectedProducts,
  };
}
