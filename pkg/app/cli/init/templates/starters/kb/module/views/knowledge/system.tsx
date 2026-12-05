// System: the native graph model from model/ — workflows, components by surface,
// behaviors & transitions, logical data model, and model catalog.
import { useEffect } from "react";
import { SectionBody, sectionStatus, useMarkReady, useViewParams } from "@rhizome/kit";
import { NativeSystemBody } from "./system-native.tsx";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import "./knowledge.css";
import "./areas.css";

export default function System() {
  const { product } = useViewParams(),
    selectedProduct = typeof product === "string" && product ? product : undefined,
    native = useNativeModelSnapshot(selectedProduct ? { selectedProduct } : undefined),
    markReady = useMarkReady();
  useEffect(() => {
    if (!native.loading) markReady();
  }, [native.loading, markReady]);
  return (
    <main className="ak-page ak-site">
      <SectionBody status={sectionStatus(native.query)} what="the system model">
        {() => <NativeSystemBody native={native} />}
      </SectionBody>
    </main>
  );
}
