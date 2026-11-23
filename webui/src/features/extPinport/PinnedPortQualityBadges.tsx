import { Badge } from "../../components/ui/Badge";
import { usageNativeText } from "../extQuality/qualityText";
import { usePinportI18n } from "./i18n/usePinportI18n";
import type { mapPinport } from "./mapping";

const scoreVariants = { high: "success", medium: "warning", low: "danger", unrated: "muted" } as const;

export function PinnedPortQualityBadges({ quality }: { quality: ReturnType<typeof mapPinport>["quality"] }) {
  const t = usePinportI18n();
  const { scoreDisplay, scoreTier } = quality;

  return (
    <div className="pinned-ports-badges">
      <Badge variant={scoreVariants[scoreTier]}>
        {typeof scoreDisplay === "number" ? scoreDisplay : t(scoreDisplay)}
      </Badge>
      <span>{usageNativeText(t, quality)}</span>
    </div>
  );
}
