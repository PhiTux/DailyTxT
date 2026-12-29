import { Marked } from 'marked';
import DOMPurify from 'dompurify';

// Own Marked instance, so the configuration does not depend on which
// component happened to call the global `marked.use()` first.
const md = new Marked({
	breaks: true,
	gfm: true
});

// Open every link (markdown or raw HTML) in a new tab without leaking the referrer.
DOMPurify.addHook('afterSanitizeAttributes', (node) => {
	if (node.tagName === 'A' && node.hasAttribute('href')) {
		node.setAttribute('target', '_blank');
		node.setAttribute('rel', 'noopener noreferrer');
	}
});

// Checkboxes are needed for markdown task lists ("- [x]"), all other inputs are removed.
DOMPurify.addHook('uponSanitizeElement', (node, data) => {
	if (data.tagName === 'input' && node.getAttribute('type')?.toLowerCase() !== 'checkbox') {
		node.remove();
	}
});

// Not executable, but a log could imitate a login form that sends the password to
// a foreign server, or change the look of the whole page (<style> is not limited to the log).
// The text inside of these elements is kept (except for <style>).
const FORBIDDEN_TAGS = [
	'style',
	'form',
	'button',
	'textarea',
	'select',
	'option',
	'optgroup',
	'datalist'
];

/**
 * Renders user-written markdown (which may contain HTML) to sanitized HTML.
 * Formatting HTML (e.g. <u>, <mark>, <details>, tables, images, inline styles) is kept,
 * while anything that can execute code (scripts, event handlers, javascript: URLs,
 * iframes, objects, ...) is removed, as well as forms and <style>. Logs may come from
 * imported files of unknown origin, so the output must always be sanitized before it is passed to {@html}.
 * @param {string | undefined | null} text
 * @returns {string}
 */
export function renderMarkdown(text) {
	if (!text) return '';
	return DOMPurify.sanitize(md.parse(text, { async: false }), { FORBID_TAGS: FORBIDDEN_TAGS });
}

/**
 * Sanitizes a search result snippet. The backend already escapes the user content and
 * only adds <b>/<em> itself, so nothing else (and no attributes) is allowed here.
 * @param {string | undefined | null} snippet
 * @returns {string}
 */
export function sanitizeSearchSnippet(snippet) {
	if (!snippet) return '';
	return DOMPurify.sanitize(snippet, {
		ALLOWED_TAGS: ['b', 'em'],
		ALLOWED_ATTR: [],
		ALLOW_DATA_ATTR: false,
		ALLOW_ARIA_ATTR: false
	});
}

/**
 * Escapes a plain string so it can safely be interpolated into HTML
 * (e.g. as a parameter of a translation rendered with {@html}).
 * @param {string | undefined | null} str
 * @returns {string}
 */
export function escapeHtml(str) {
	return String(str ?? '')
		.replaceAll('&', '&amp;')
		.replaceAll('<', '&lt;')
		.replaceAll('>', '&gt;')
		.replaceAll('"', '&quot;')
		.replaceAll("'", '&#39;');
}
