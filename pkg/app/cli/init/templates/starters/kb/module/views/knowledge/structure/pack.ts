// Circle packing and zoom interpolation, ported from d3-hierarchy's pack (front-chain sibling
// packing, Welzl-style enclosing circle) and d3-interpolate's interpolateZoom, because views may
// not import d3. Pure and kit-free so `node --test` can import it. The shuffle in the enclosing
// circle uses d3's fixed-seed LCG, so the same input always lays out the same way.

export type Circle = { x: number; y: number; r: number };

/** A node to pack: leaves weigh `value` (radius ∝ √value); parents enclose their children, or weigh `value` too when `pack` sizes them. */
export type Packable<T> = Circle & { value: number; children: T[] };

function lcg() {
  let s = 1;

  return () => (s = (1664525 * s + 1013904223) % 4294967296) / 4294967296;
}

function shuffle<T>(array: T[], random: () => number) {
  let m = array.length;

  while (m) {
    const i = (random() * m--) | 0;
    [array[m], array[i]] = [array[i], array[m]];
  }

  return array;
}

// --- enclosing circle -------------------------------------------------------------------------

const enclosesNot = (a: Circle, b: Circle) => {
  const dr = a.r - b.r,
    dx = b.x - a.x,
    dy = b.y - a.y;

  return dr < 0 || dr * dr < dx * dx + dy * dy;
};

const enclosesWeak = (a: Circle, b: Circle) => {
  const dr = a.r - b.r + Math.max(a.r, b.r, 1) * 1e-9,
    dx = b.x - a.x,
    dy = b.y - a.y;

  return dr > 0 && dr * dr > dx * dx + dy * dy;
};

const enclosesWeakAll = (a: Circle, B: Circle[]) => B.every((b) => enclosesWeak(a, b));

function encloseBasis2(a: Circle, b: Circle): Circle {
  const x21 = b.x - a.x,
    y21 = b.y - a.y,
    r21 = b.r - a.r,
    l = Math.sqrt(x21 * x21 + y21 * y21);

  return {
    x: (a.x + b.x + (x21 / l) * r21) / 2,
    y: (a.y + b.y + (y21 / l) * r21) / 2,
    r: (l + a.r + b.r) / 2,
  };
}

function encloseBasis3(a: Circle, b: Circle, c: Circle): Circle {
  const { x: x1, y: y1, r: r1 } = a,
    a2 = x1 - b.x,
    a3 = x1 - c.x,
    b2 = y1 - b.y,
    b3 = y1 - c.y,
    c2 = b.r - r1,
    c3 = c.r - r1,
    d1 = x1 * x1 + y1 * y1 - r1 * r1,
    d2 = d1 - b.x * b.x - b.y * b.y + b.r * b.r,
    d3 = d1 - c.x * c.x - c.y * c.y + c.r * c.r,
    ab = a3 * b2 - a2 * b3,
    xa = (b2 * d3 - b3 * d2) / (ab * 2) - x1,
    xb = (b3 * c2 - b2 * c3) / ab,
    ya = (a3 * d2 - a2 * d3) / (ab * 2) - y1,
    yb = (a2 * c3 - a3 * c2) / ab,
    A = xb * xb + yb * yb - 1,
    B = 2 * (r1 + xa * xb + ya * yb),
    C = xa * xa + ya * ya - r1 * r1,
    r = -(Math.abs(A) > 1e-6 ? (B + Math.sqrt(B * B - 4 * A * C)) / (2 * A) : C / B);

  return { x: x1 + xa + xb * r, y: y1 + ya + yb * r, r };
}

function encloseBasis(B: Circle[]): Circle {
  if (B.length === 1) return { x: B[0].x, y: B[0].y, r: B[0].r };

  if (B.length === 2) return encloseBasis2(B[0], B[1]);

  return encloseBasis3(B[0], B[1], B[2]);
}

function extendBasis(B: Circle[], p: Circle): Circle[] {
  if (enclosesWeakAll(p, B)) return [p];

  for (const b of B) {
    if (enclosesNot(p, b) && enclosesWeakAll(encloseBasis2(b, p), B)) return [b, p];
  }

  for (let i = 0; i < B.length - 1; ++i) {
    for (let j = i + 1; j < B.length; ++j) {
      if (
        enclosesNot(encloseBasis2(B[i], B[j]), p) &&
        enclosesNot(encloseBasis2(B[i], p), B[j]) &&
        enclosesNot(encloseBasis2(B[j], p), B[i]) &&
        enclosesWeakAll(encloseBasis3(B[i], B[j], p), B)
      )
        return [B[i], B[j], p];
    }
  }

  throw new Error("enclosing circle: no basis");
}

/** The smallest circle enclosing every circle. */
export function enclose(circles: Circle[], random = lcg()): Circle | undefined {
  const list = shuffle([...circles], random);
  let B: Circle[] = [];
  let e: Circle | undefined;

  for (let i = 0; i < list.length;) {
    const p = list[i];

    if (e && enclosesWeak(e, p)) ++i;
    else {
      B = extendBasis(B, p);
      e = encloseBasis(B);
      i = 0;
    }
  }

  return e;
}

// --- sibling packing --------------------------------------------------------------------------

function place(b: Circle, a: Circle, c: Circle) {
  const dx = b.x - a.x,
    dy = b.y - a.y,
    d2 = dx * dx + dy * dy;

  if (d2) {
    const a2 = (a.r + c.r) ** 2,
      b2 = (b.r + c.r) ** 2;

    if (a2 > b2) {
      const x = (d2 + b2 - a2) / (2 * d2),
        y = Math.sqrt(Math.max(0, b2 / d2 - x * x));

      c.x = b.x - x * dx - y * dy;
      c.y = b.y - x * dy + y * dx;
    } else {
      const x = (d2 + a2 - b2) / (2 * d2),
        y = Math.sqrt(Math.max(0, a2 / d2 - x * x));

      c.x = a.x + x * dx - y * dy;
      c.y = a.y + x * dy + y * dx;
    }
  } else {
    c.x = a.x + c.r;
    c.y = a.y;
  }
}

const intersects = (a: Circle, b: Circle) => {
  const dr = a.r + b.r - 1e-6,
    dx = b.x - a.x,
    dy = b.y - a.y;

  return dr > 0 && dr * dr > dx * dx + dy * dy;
};

type Link = { _: Circle; next: Link; previous: Link };

// SAFETY: packSiblings sets next and previous on every link before reading them.
const link = (c: Circle) => ({ _: c }) as Link;

function score(node: Link) {
  const a = node._,
    b = node.next._,
    ab = a.r + b.r,
    dx = (a.x * b.r + b.x * a.r) / ab,
    dy = (a.y * b.r + b.y * a.r) / ab;

  return dx * dx + dy * dy;
}

/** Packs circles (radii set) tangent around the origin in order; returns the enclosing radius. */
export function packSiblings(circles: Circle[], random = lcg()): number {
  const n = circles.length;

  if (!n) return 0;
  let a: Link, b: Link, c: Link;
  const first = circles[0];
  first.x = 0;
  first.y = 0;

  if (n === 1) return first.r;
  const second = circles[1];
  first.x = -second.r;
  second.x = first.r;
  second.y = 0;

  if (n === 2) return first.r + second.r;
  place(second, first, circles[2]);

  // The front chain starts as the first three circles.
  a = link(first);
  b = link(second);
  c = link(circles[2]);
  a.next = c.previous = b;
  b.next = a.previous = c;
  c.next = b.previous = a;

  pack: for (let i = 3; i < n; ++i) {
    place(a._, b._, circles[i]);
    c = link(circles[i]);

    // Find the closest intersecting circle on the front chain, measured along the chain.
    let j = b.next,
      k = a.previous,
      sj = b._.r,
      sk = a._.r;

    do {
      if (sj <= sk) {
        if (intersects(j._, c._)) {
          b = j;
          a.next = b;
          b.previous = a;
          --i;
          continue pack;
        }

        sj += j._.r;
        j = j.next;
      } else {
        if (intersects(k._, c._)) {
          a = k;
          a.next = b;
          b.previous = a;
          --i;
          continue pack;
        }

        sk += k._.r;
        k = k.previous;
      }
    } while (j !== k.next);

    // Insert c between a and b, then pick the chain pair closest to the centroid.
    c.previous = a;
    c.next = b;
    a.next = b.previous = b = c;
    let aa = score(a);

    while ((c = c.next) !== b) {
      const ca = score(c);

      if (ca < aa) {
        a = c;
        aa = ca;
      }
    }

    b = a.next;
  }

  const chain = [b._];
  c = b;

  while ((c = c.next) !== b) chain.push(c._);
  // SAFETY: the chain holds at least three circles here, so it has an enclosing circle.
  const e = enclose(chain, random)!;

  for (const circle of circles) {
    circle.x -= e.x;
    circle.y -= e.y;
  }

  return e.r;
}

/**
 * Lays a tree out as nested circles in a `size`×`size` square, like d3.pack with
 * `padding(node, depth)` between a node's children and its rim and their parent's rim, plus
 * `rim(node)` more between the children and the rim only. A parent for which `sized` holds weighs
 * its own `value`, like a leaf, and its children shrink to fit inside it. Mutates x, y, r on
 * every node.
 */
export function pack<T extends Packable<T>>(
  root: T,
  size: number,
  padding: (node: T, depth: number) => number,
  sized: (node: T) => boolean = () => false,
  rim: (node: T) => number = () => 0,
) {
  const random = lcg();

  const post = (node: T, depth: number, visit: (n: T, d: number) => void) => {
    for (const child of node.children) post(child, depth + 1, visit);
    visit(node, depth);
  };

  // Coordinates are relative to the parent until the final translate, so this scales a subtree.
  const shrink = (node: T, s: number) => {
    for (const child of node.children) {
      child.x *= s;
      child.y *= s;
      child.r *= s;
      shrink(child, s);
    }
  };

  const packChildren = (k: number) => (node: T, depth: number) => {
    if (!node.children.length) {
      node.r = Math.sqrt(Math.max(0, node.value));

      return;
    }

    const r = padding(node, depth) * k || 0;

    if (r) for (const child of node.children) child.r += r;
    const e = packSiblings(node.children, random);

    if (r) for (const child of node.children) child.r -= r;
    node.r = e + r + rim(node) * k;

    if (!sized(node)) return;
    // The children keep the 2r rim gap an unsized parent leaves, unless it takes half the radius.
    const want = Math.sqrt(Math.max(0, node.value));
    const room = Math.max(want - 2 * r, want / 2);

    if (e - r > room) shrink(node, room / (e - r));
    node.r = want;
  };

  // Padding is in output units, so it converts at the scale the layout ends up at. Packing
  // unpadded first, then twice at the scale the last pass reached, gets close enough.
  for (const pass of [0, 1, 2]) post(root, 0, packChildren(pass ? root.r / size : 0));
  const k = root.r > 0 ? size / (2 * root.r) : 1;
  root.x = size / 2;
  root.y = size / 2;
  root.r *= k;

  const translate = (node: T) => {
    for (const child of node.children) {
      child.r *= k;
      child.x = node.x + k * child.x;
      child.y = node.y + k * child.y;
      translate(child);
    }
  };

  translate(root);
}

// --- zoom -------------------------------------------------------------------------------------

/** A view: centre x, centre y, and the width shown. */
export type View = [number, number, number];

const cosh = (x: number) => ((x = Math.exp(x)) + 1 / x) / 2;

const sinh = (x: number) => ((x = Math.exp(x)) - 1 / x) / 2;

const tanh = (x: number) => ((x = Math.exp(2 * x)) - 1) / (x + 1);

/** Smooth pan-and-zoom between two views (van Wijk and Nuij), with a natural duration in ms. */
export function interpolateZoom(p0: View, p1: View): ((t: number) => View) & { duration: number } {
  const rho = Math.SQRT2,
    rho2 = 2,
    rho4 = 4;

  const [ux0, uy0, w0] = p0,
    [ux1, uy1, w1] = p1,
    dx = ux1 - ux0,
    dy = uy1 - uy0,
    d2 = dx * dx + dy * dy;

  let S: number;
  let i: (t: number) => View;

  if (d2 < 1e-12) {
    S = Math.log(w1 / w0) / rho;
    i = (t) => [ux0 + t * dx, uy0 + t * dy, w0 * Math.exp(rho * t * S)];
  } else {
    const d1 = Math.sqrt(d2),
      b0 = (w1 * w1 - w0 * w0 + rho4 * d2) / (2 * w0 * rho2 * d1),
      b1 = (w1 * w1 - w0 * w0 - rho4 * d2) / (2 * w1 * rho2 * d1),
      r0 = Math.log(Math.sqrt(b0 * b0 + 1) - b0),
      r1 = Math.log(Math.sqrt(b1 * b1 + 1) - b1);

    S = (r1 - r0) / rho;
    i = (t) => {
      const s = t * S,
        coshr0 = cosh(r0),
        u = (w0 / (rho2 * d1)) * (coshr0 * tanh(rho * s + r0) - sinh(r0));

      return [ux0 + u * dx, uy0 + u * dy, (w0 * coshr0) / cosh(rho * s + r0)];
    };
  }

  return Object.assign(i, { duration: (S * 1000 * rho) / Math.SQRT2 });
}

export const easeCubicInOut = (t: number) => ((t *= 2) <= 1 ? t * t * t : (t -= 2) * t * t + 2) / 2;
