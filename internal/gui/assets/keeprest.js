// A provider editor's "Keep the conversation through a short rest" row
// under Advanced (provider.KeepThroughRest), unticked by default. Ticked,
// a rate limit or a failure still sets the account aside for a moment, as
// the vendor's answer says, but the conversation stays with it, and once
// the rest is over the next turn goes back to the account that has the
// cache (#4030, a Kimi subscription's pool). Offered to a provider of the
// user's, a plugin's, and a signed-in subscription's
// (provider.TakesKeepThroughRest). app.js imports this when it draws the
// editor, so it weighs nothing on the core.
window.keepThroughRestRow = function ({ draft, at }) {
  const [ktk, kcb] = tick(t("Keep the conversation through a short rest"), !!draft.keepThroughRest);
  kcb.onchange = () => { draft.keepThroughRest = !!kcb.checked; };
  at.replaceWith(...field(t("Keeps"), ktk, t("Kept: a rate limit or a failure still sets it aside for a moment, but the conversation stays with it, and once the rest is over the next turn goes back to it.")));
};
