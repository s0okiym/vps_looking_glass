const sections = Array.from(document.querySelectorAll('.toc a'), link => ({
  link, heading: document.getElementById(link.hash.slice(1))
}));
let active;
function syncContents() {
  const end = window.scrollY + innerHeight >= document.documentElement.scrollHeight - 2;
  const current = end ? sections.at(-1) :
      sections.findLast(item => item.heading.getBoundingClientRect().top <= 130) || sections[0];
  if (current === active) return;
  active?.link.removeAttribute('aria-current');
  current.link.setAttribute('aria-current', 'location');
  active = current;
}
window.addEventListener('scroll', syncContents, {passive: true});
window.addEventListener('resize', syncContents);
syncContents();
