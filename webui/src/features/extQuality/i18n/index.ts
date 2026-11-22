import { qualityCommonZhToEn } from "./common";
import { qualityNodesZhToEn } from "./nodes";
import { qualityPageZhToEn } from "./page";

export const EXT_QUALITY_ZH_TO_EN = {
  ...qualityCommonZhToEn,
  ...qualityNodesZhToEn,
  ...qualityPageZhToEn,
} as const;
