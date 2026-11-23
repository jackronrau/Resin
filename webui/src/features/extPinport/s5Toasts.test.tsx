import { renderToStaticMarkup } from "react-dom/server";
import { StaticRouter } from "react-router-dom/server";
import { expect, it, vi } from "vitest";
import { S5Toasts } from "./S5Toasts";

it("renders a toast with a link to extension settings", () => {
  const markup = renderToStaticMarkup(
    <StaticRouter location="/nodes">
      <S5Toasts
        toasts={[{
          id: 1,
          tone: "error",
          text: "Configure a public host first",
          link: { to: "/ext-settings", label: "Open Extension Settings" },
        }]}
        onDismiss={vi.fn()}
      />
    </StaticRouter>,
  );

  expect(markup).toContain('class="toast-container"');
  expect(markup).toContain('class="toast-item toast-error"');
  expect(markup).toContain("Configure a public host first");
  expect(markup).toMatch(/<a[^>]*href="\/ext-settings"[^>]*>Open Extension Settings<\/a>/);
});
