import { createContext } from "react";
import type {
  TemplateDetail,
  TemplateMetadataPatch,
  TemplateOverride,
} from "../types";
export type Upload = { file: File; yaml: string };
export type Draft = {
  base: TemplateDetail;
  patch: TemplateMetadataPatch;
  upload?: Upload;
  override?: TemplateOverride;
  original?: TemplateOverride;
};
// Kept only for this document's lifetime. Never persist uploaded archives.
export const drafts = new Map<string, Draft>();
export const draftKey = (user: string, name = "") =>
  JSON.stringify([user, name]);
export const DraftContext = createContext<{
  stage: (
    name: string,
    patch: TemplateMetadataPatch,
  ) => Promise<TemplateDetail>;
  override?: TemplateOverride;
  stageOverride: (original: TemplateOverride, next: TemplateOverride) => void;
  creating: boolean;
} | null>(null);
