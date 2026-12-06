// Data hooks for the vault views. Integration replaces these bodies with the adapter over
// lib/outline.ts (SPEC-0145); the signatures are the contract the views build against.
import { useQuery } from "@tanstack/react-query";
import type { ClaimPage, ClaimScope, VaultOutline } from "./model.ts";

export function useVaultOutline(product: string) {
  return useQuery<VaultOutline>({
    queryKey: ["kb-vault-outline", product],
    queryFn: async () => {
      throw new Error("vault outline not wired yet");
    },
  });
}

export function useClaimPage(scope: ClaimScope | null, offset: number) {
  return useQuery<ClaimPage>({
    queryKey: ["kb-vault-claims", scope, offset],
    enabled: scope !== null,
    queryFn: async () => {
      throw new Error("claim pages not wired yet");
    },
  });
}
