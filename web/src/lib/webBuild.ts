import { toast } from "~/state/toast";
import { tr } from "~/lib/i18n";

let told = false;

/**
 * After the hub restarts, tells a page left open that the hub now serves
 * another build, which the code on the page may no longer match. The
 * desktop app serves its own copy of the web client, so its page always matches.
 */
export async function checkWebBuild() {
  // The built bundle this page runs; a page from the Vite dev server has none.
  const entry = document.querySelector('script[type="module"][src^="/assets/"]')?.getAttribute("src");
  if (!entry || told) return;
  const html = await (await fetch("/", { cache: "no-store" })).text();
  if (html.includes(entry)) return;
  told = true;
  toast(tr("Trizano was updated"), tr("Reload the page to use the new version"), {
    duration: 0,
    actions: [{ label: tr("Refresh"), run: () => location.reload() }],
  });
}
