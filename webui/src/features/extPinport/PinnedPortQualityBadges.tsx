import { Badge } from "../../components/ui/Badge";
import { usePinportI18n } from "./i18n/usePinportI18n";
import type { mapPinport } from "./mapping";

const scoreVariants = { high: "success", medium: "warning", low: "danger", unrated: "muted" } as const;

export function PinnedPortQualityBadges({
  quality: { scoreDisplay, scoreTier, usageKey, nativeKey },
}: { quality: ReturnType<typeof mapPinport>["quality"] }) {
  const t = usePinportI18n();

  return (
    <div className="pinned-ports-badges">
      <Badge variant={scoreVariants[scoreTier]}>
        {typeof scoreDisplay === "number" ? scoreDisplay : t(scoreDisplay)}
      </Badge>
      {usageKey !== "未知" && <Badge variant="muted">{t(usageKey)}</Badge>}
      {nativeKey !== "未知" && <Badge variant="muted">{t(nativeKey)}</Badge>}
    </div>
  );
}
