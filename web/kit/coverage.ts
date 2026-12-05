// What a GraphQL response's `extensions` said about its data: typed-root
// coverage, truncated capped reads, and the index/validation generations it
// was read at. Each is kept by the data object it arrived with.
import { replaceEqualDeep } from "@tanstack/react-query";

import { isPlainObject, isString } from "../src/api/parse";
import type {
  PublicGraphQLExtensions,
  PublicTruncation,
  PublicTypedRootCoverage,
} from "../src/api/publicGraphQLTypes";

/** How completely one typed root was read; see `typedRootCoverage`. */
export type TypedRootCoverage = PublicTypedRootCoverage;

/** A capped read that stopped at its limit; see `truncation`. */
export type Truncation = PublicTruncation;

type Coverage = Readonly<Record<string, TypedRootCoverage>>;

type ResponseFacts = {
  coverage?: Coverage;
  truncated?: readonly Truncation[];
  generation?: string;
  generationConflict?: boolean;
  validationGeneration?: string;
  validationGenerationConflict?: boolean;
};

type GenerationField = "generation" | "validationGeneration";

export type GenerationInspection = {
  value?: string;
  conflict: boolean;
};

type GenerationStamp = {
  generation?: string;
  generationConflict?: boolean;
  validationGeneration?: string;
  validationGenerationConflict?: boolean;
};

const MAX_INSPECT_DEPTH = 2;

const MAX_INSPECT_CHILDREN = 32;

const factsByData = new WeakMap<WeakKey, ResponseFacts>();

// GraphQL data is always an object.
function isData<T>(value: T): value is T & WeakKey {
  return typeof value === "object" && value !== null;
}

const factsOf = <TData>(data: TData) => (isData(data) ? factsByData.get(data) : undefined);

function inspectGenerationField<TData>(data: TData, field: GenerationField): GenerationInspection {
  if (!isData(data)) return { conflict: false };

  const conflictField =
    field === "generation" ? "generationConflict" : "validationGenerationConflict";

  const direct = factsByData.get(data);

  if (direct !== undefined) {
    return {
      value: direct[conflictField] ? undefined : direct[field],
      conflict: direct[conflictField] === true,
    };
  }

  const visited = new Set<WeakKey>([data]);
  let found: string | undefined;
  let conflict = false;
  let truncated = false;

  const inspect = (container: WeakKey, depth: number) => {
    if (conflict || depth > MAX_INSPECT_DEPTH) return;

    const visit = (child: WeakKey) => {
      if (visited.has(child)) return;
      visited.add(child);

      const childFacts = factsByData.get(child);

      if (childFacts !== undefined) {
        if (childFacts[conflictField] === true) {
          conflict = true;

          return;
        }

        const value = childFacts[field];

        if (value !== undefined) {
          if (found === undefined) found = value;
          else if (found !== value) conflict = true;
        }

        return;
      }

      if (depth < MAX_INSPECT_DEPTH) inspect(child, depth + 1);
    };

    if (Array.isArray(container)) {
      if (container.length > MAX_INSPECT_CHILDREN) truncated = true;

      const limit = Math.min(container.length, MAX_INSPECT_CHILDREN);

      for (let index = 0; index < limit && !conflict; index += 1) {
        const child = container[index];

        if (isData(child)) visit(child);
      }

      return;
    }

    if (!isPlainObject(container)) return;

    let seen = 0;

    for (const key in container) {
      if (!Object.hasOwn(container, key)) continue;

      if (conflict) break;

      if (seen >= MAX_INSPECT_CHILDREN) {
        truncated = true;
        break;
      }

      seen += 1;
      const child = container[key];

      if (isData(child)) visit(child);
    }
  };

  inspect(data, 1);

  if (conflict) return { conflict: true };

  if (truncated) return { conflict: false };

  return { value: found, conflict: false };
}

function generationFromSource<TSource>(source: TSource): GenerationStamp {
  if (isString(source)) return { generation: source };

  if (!isData(source)) return {};

  const direct = factsByData.get(source);

  if (direct !== undefined) {
    return {
      generation: direct.generation,
      generationConflict: direct.generationConflict,
      validationGeneration: direct.validationGeneration,
      validationGenerationConflict: direct.validationGenerationConflict,
    };
  }

  if (
    isPlainObject(source) &&
    (isString(source.generation) || isString(source.validationGeneration))
  ) {
    return {
      generation: isString(source.generation) ? source.generation : undefined,
      validationGeneration: isString(source.validationGeneration)
        ? source.validationGeneration
        : undefined,
    };
  }

  const gen = inspectGenerationField(source, "generation");
  const valGen = inspectGenerationField(source, "validationGeneration");

  return {
    generation: gen.value,
    generationConflict: gen.conflict || undefined,
    validationGeneration: valGen.value,
    validationGenerationConflict: valGen.conflict || undefined,
  };
}

/**
 * Typed-root coverage for data that `graphql` or `useGraphQL` returned, keyed
 * by response alias: whether each generated type root (such as
 * `assertion(first: 5000)`) returned every match. Status `complete` means it
 * did; any other status means the array is not the whole set and must be
 * disclosed. Undefined for data the kit did not read or a query with no typed
 * root. Nested relation lists are not covered: declared relation fields without
 * `first` return every row.
 */
export function typedRootCoverage<TData>(data: TData): Coverage | undefined {
  return factsOf(data)?.coverage;
}

/**
 * The capped reads in data that `graphql` or `useGraphQL` returned that
 * stopped at their limit: `nodes(refs:)`, `search`, and `neighborhood`, each
 * as `{ path, returned, limit }`. Empty when nothing was cut off.
 */
export function truncation<TData>(data: TData): readonly Truncation[] {
  return factsOf(data)?.truncated ?? [];
}

/**
 * The index generation a kit read was answered at, when the server sent one.
 * Plain objects and arrays wrapping kit reads inherit their unanimous generation.
 */
export function inspectResponseGeneration<TData>(data: TData): GenerationInspection {
  return inspectGenerationField(data, "generation");
}

export function inspectResponseValidationGeneration<TData>(data: TData): GenerationInspection {
  return inspectGenerationField(data, "validationGeneration");
}

export function responseGeneration<TData>(data: TData): string | undefined {
  return inspectGenerationField(data, "generation").value;
}

/**
 * The validation generation a kit read was answered at, when the query selected
 * validation or `issueCount`. Plain objects and arrays wrapping kit reads inherit
 * their unanimous validation generation.
 */
export function responseValidationGeneration<TData>(data: TData): string | undefined {
  return inspectGenerationField(data, "validationGeneration").value;
}

/**
 * Explicitly attach generation facts to transformed data returned by a
 * composite `useQuery`. `source` may be a generation string, an object with
 * `{ generation?, validationGeneration? }`, or one or more `graphql()` /
 * `readNodes()` results (directly, in an array, or in an object).
 */
export function stampGeneration<TData, TSource = unknown>(data: TData, source: TSource): TData {
  if (!isData(data)) return data;

  const { generation, generationConflict, validationGeneration, validationGenerationConflict } =
    generationFromSource(source);

  if (
    generation === undefined &&
    !generationConflict &&
    validationGeneration === undefined &&
    !validationGenerationConflict
  )
    return data;

  const existing = factsByData.get(data);
  const facts: ResponseFacts = existing ? { ...existing } : {};

  if (generationConflict) {
    facts.generation = undefined;
    facts.generationConflict = true;
  } else if (generation !== undefined) {
    facts.generation = generation;
    facts.generationConflict = undefined;
  }

  if (validationGenerationConflict) {
    facts.validationGeneration = undefined;
    facts.validationGenerationConflict = true;
  } else if (validationGeneration !== undefined) {
    facts.validationGeneration = validationGeneration;
    facts.validationGenerationConflict = undefined;
  }

  factsByData.set(data, facts);

  return data;
}

/** Attach a response's extensions to the data they describe, replacing older facts. */
export function recordResponse<TData>(
  data: TData,
  extensions: PublicGraphQLExtensions | undefined,
) {
  if (!isData(data)) return;

  const facts: ResponseFacts = {};

  if (extensions?.typedRoots) facts.coverage = extensions.typedRoots;

  if (extensions?.truncated?.length) facts.truncated = extensions.truncated;

  if (isString(extensions?.generation)) facts.generation = extensions.generation;

  if (isString(extensions?.validationGeneration))
    facts.validationGeneration = extensions.validationGeneration;

  factsByData.set(data, facts);
}

/**
 * TanStack's structural sharing, but an equal previous data object takes the
 * newer response's facts, so its coverage and generation stay true. Every kit
 * query client uses it.
 */
export function shareResponse<TData>(previous: TData | undefined, next: TData): TData {
  const shared = replaceEqualDeep(previous, next);

  if (shared !== next && isData(shared)) {
    const facts = factsOf(next);

    if (facts) {
      factsByData.set(shared, facts);
    } else {
      const generation = inspectResponseGeneration(next);
      const validationGeneration = inspectResponseValidationGeneration(next);

      if (
        generation.value !== undefined ||
        generation.conflict ||
        validationGeneration.value !== undefined ||
        validationGeneration.conflict
      ) {
        const inherited: ResponseFacts = {};

        if (generation.conflict) inherited.generationConflict = true;
        else if (generation.value !== undefined) inherited.generation = generation.value;

        if (validationGeneration.conflict) inherited.validationGenerationConflict = true;
        else if (validationGeneration.value !== undefined)
          inherited.validationGeneration = validationGeneration.value;

        factsByData.set(shared, inherited);
      } else {
        factsByData.delete(shared);
      }
    }
  }

  return shared;
}
