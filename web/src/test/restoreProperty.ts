type PatchTarget = typeof globalThis | HTMLElement | SVGElement;

export function restoreProperty(
  target: PatchTarget,
  property: string,
  descriptor: PropertyDescriptor | undefined,
): void {
  if (descriptor) {
    Object.defineProperty(target, property, descriptor);

    return;
  }

  Reflect.deleteProperty(target, property);
}
