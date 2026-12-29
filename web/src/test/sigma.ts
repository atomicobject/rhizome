import { act } from "@testing-library/react";
import Sigma from "sigma";

export function isSigma(value: unknown): value is Sigma {
  return value instanceof Sigma;
}

export function clickNode(sigma: Sigma, node: string, original = new MouseEvent("click")) {
  const event = {
    x: 0,
    y: 0,
    sigmaDefaultPrevented: false,
    preventSigmaDefault: () => undefined,
    original,
  };

  act(() => {
    sigma.emit("clickNode", { node, event, preventSigmaDefault: () => undefined });
  });
}
