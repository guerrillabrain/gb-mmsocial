// GB.mmsocial webapp: draws the approved "Header Ribbon" frame on GB.mmsocial preview cards.
// Cards are identified by the post prop "gb_mmsocial_urls", which the server writes with the
// title links of the cards it added. Other attachments and Mattermost's own previews are untouched.
(function () {
    'use strict';

    var PLUGIN_ID = 'io.gb.mmsocial';
    var MARKER_PROP = 'gb_mmsocial_urls';
    var LEGACY_MARKER_PROP = 'bohica_social_urls';
    var LIST_PREFIX = 'messageAttachmentList_';
    var CARD_CLASS = 'gb-mmsocial-card';
    var RIBBON_CLASS = 'gb-mmsocial-ribbon';
    var STYLE_ID = 'gb-mmsocial-ribbon-style';
    var MAX_FETCH_ATTEMPTS = 2;
    var FETCH_COOLDOWN_MS = 1500;
    var POST_ID_RE = /^[a-z0-9]{26}$/;
    var ANCESTOR_ID_RE = /^(?:messageAttachmentList_|rhsPostMessageText_|postMessageText_|rhsPost_|searchResult_|post_body_|post_)([a-z0-9]{26})$/;
    var BODY_ID_RE = /^([a-z0-9]{26})_message$/;
    var CARD_SELECTOR = '.attachment, .mm-blocks > .mm-blocks-container > .mm-blocks-container';

    var ICONS = {
        x: 'M18.244 2.25h3.308l-7.227 8.26 8.502 11.24H16.17l-5.214-6.817L4.99 21.75H1.68l7.73-8.835L1.254 2.25H8.08l4.713 6.231zm-1.161 17.52h1.833L7.084 4.126H5.117z',
        reddit: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm5.8 11.3a1.6 1.6 0 0 1-2.7 1.1c-1 .7-2.3 1.1-3.7 1.1l.7 3.2a.4.4 0 0 1-.8.2l-.8-3.6c-1.5 0-2.8-.4-3.8-1.1a1.6 1.6 0 1 1-1.7-2.7 2.3 2.3 0 0 1 3.8-.9c.9-.5 2.1-.8 3.4-.8l.7-3 2 .4a1.2 1.2 0 1 0 1.1-.6l-2.3-.5a.4.4 0 0 0-.5.3l-.7 3.3c1.3.1 2.4.4 3.3.9a2.3 2.3 0 0 1 3.5 1.1 1.6 1.6 0 0 1-.5 3.6zM9 13a1 1 0 1 0 0 2 1 1 0 0 0 0-2zm6 0a1 1 0 1 0 0 2 1 1 0 0 0 0-2z',
        instagram: 'M7.8 2h8.4A5.8 5.8 0 0 1 22 7.8v8.4a5.8 5.8 0 0 1-5.8 5.8H7.8A5.8 5.8 0 0 1 2 16.2V7.8A5.8 5.8 0 0 1 7.8 2zm-.2 2A3.6 3.6 0 0 0 4 7.6v8.8A3.6 3.6 0 0 0 7.6 20h8.8a3.6 3.6 0 0 0 3.6-3.6V7.6A3.6 3.6 0 0 0 16.4 4H7.6zm9.65 1.5a1.25 1.25 0 1 1 0 2.5 1.25 1.25 0 0 1 0-2.5zM12 7a5 5 0 1 1 0 10 5 5 0 0 1 0-10zm0 2a3 3 0 1 0 0 6 3 3 0 0 0 0-6z',
        youtube: 'M23.5 6.2a3 3 0 0 0-2.1-2.1C19.5 3.5 12 3.5 12 3.5s-7.5 0-9.4.6A3 3 0 0 0 .5 6.2 31.4 31.4 0 0 0 0 12a31.4 31.4 0 0 0 .5 5.8 3 3 0 0 0 2.1 2.1c1.9.6 9.4.6 9.4.6s7.5 0 9.4-.6a3 3 0 0 0 2.1-2.1A31.4 31.4 0 0 0 24 12a31.4 31.4 0 0 0-.5-5.8zM9.6 15.6V8.4l6.2 3.6-6.2 3.6z',
        tiktok: 'M16.6 5.82A4.28 4.28 0 0 1 15.54 3h-3.09v12.4a2.59 2.59 0 0 1-2.59 2.5 2.59 2.59 0 0 1-2.59-2.59 2.59 2.59 0 0 1 2.59-2.59c.27 0 .52.04.76.12V9.68a5.7 5.7 0 0 0-.76-.05A5.68 5.68 0 0 0 4.18 15.3 5.68 5.68 0 0 0 9.86 21a5.68 5.68 0 0 0 5.68-5.68V9.01a7.3 7.3 0 0 0 4.28 1.38V7.3a4.3 4.3 0 0 1-3.22-1.48z',
        babylonbee: 'M12 2L4 6.5v11L12 22l8-4.5v-11L12 2zm0 2.3l6 3.4v6.6l-6 3.4-6-3.4V7.7l6-3.4zM9 9.5v5l3 1.7 3-1.7v-5L12 7.8 9 9.5z',
        notthebee: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm0 2.4c1.7 0 3.3.6 4.6 1.5L5.9 16.6A7.6 7.6 0 0 1 12 4.4zm0 15.2c-1.7 0-3.3-.6-4.6-1.5L18.1 7.4A7.6 7.6 0 0 1 12 19.6z',
        facebook: 'M14 13.5h2.5l1-4H14v-2c0-1.03 0-2 2-2h1.5V2.14c-.326-.043-1.557-.14-2.857-.14C11.928 2 10 3.657 10 6.7v2.8H7v4h3V22h4v-8.5z',
        web: 'M12 2a10 10 0 1 0 0 20 10 10 0 0 0 0-20zm6.9 6h-2.6a15.6 15.6 0 0 0-1.4-3.6A8 8 0 0 1 18.9 8zM12 4c.8 1.1 1.5 2.5 1.9 4h-3.8c.4-1.5 1.1-2.9 1.9-4zM4.3 14a8 8 0 0 1 0-4h3a17 17 0 0 0 0 4zm.8 2h2.6c.3 1.3.8 2.5 1.4 3.6A8 8 0 0 1 5.1 16zm2.6-8H5.1a8 8 0 0 1 4-3.6A15.6 15.6 0 0 0 7.7 8zM12 20c-.8-1.1-1.5-2.5-1.9-4h3.8c-.4 1.5-1.1 2.9-1.9 4zm2.3-6H9.7a15 15 0 0 1 0-4h4.6a15 15 0 0 1 0 4zm.6 5.6c.6-1.1 1.1-2.3 1.4-3.6h2.6a8 8 0 0 1-4 3.6zM16.7 14a17 17 0 0 0 0-4h3a8 8 0 0 1 0 4z'
    };

    var CSS = [
        '.attachment .attachment__content.' + CARD_CLASS + '{border-radius:10px;overflow:hidden;background:rgba(var(--center-channel-color-rgb,231,233,234),.02);}',
        '.attachment .attachment__content.' + CARD_CLASS + ' > .attachment__container{border-left:none !important;padding:10px 16px 10px;}',
        '.attachment .attachment__content.' + CARD_CLASS + ' .attachment__footer-container{display:none;}',
        '.mm-blocks-container.' + CARD_CLASS + '{border-radius:10px !important;overflow:hidden !important;border-left-width:1px !important;border-left-style:solid !important;border-left-color:rgba(var(--center-channel-color-rgb,231,233,234),.16) !important;background:rgba(var(--center-channel-color-rgb,231,233,234),.02);padding:0 16px 14px 16px !important;}',
        '.mm-blocks-container.' + CARD_CLASS + ' > .' + RIBBON_CLASS + '{margin:0 -16px 0 -16px;}',
        '.mm-blocks-container.' + CARD_CLASS + ' > .mm-blocks-text--subtle.mm-blocks-text--small:last-child{display:none !important;}',
        '.' + RIBBON_CLASS + '{display:flex;align-items:center;gap:8px;height:30px;padding:0 14px;background:#4b5563;color:#fff;font-size:12px;font-weight:700;letter-spacing:.06em;text-transform:uppercase;line-height:1;white-space:nowrap;overflow:hidden;user-select:none;}',
        '.' + RIBBON_CLASS + ' svg{width:15px;height:15px;flex:none;fill:#fff;display:block;}',
        '.' + RIBBON_CLASS + ' span{overflow:hidden;text-overflow:ellipsis;}'
    ].join('\n');

    function injectStyle() {
        try {
            if (document.getElementById(STYLE_ID)) {
                return;
            }
            var s = document.createElement('style');
            s.id = STYLE_ID;
            s.type = 'text/css';
            s.appendChild(document.createTextNode(CSS));
            (document.head || document.documentElement).appendChild(s);
        } catch (e) { /* ignore */ }
    }

    function hostOf(href) {
        try {
            return new URL(href, window.location.href).hostname.toLowerCase().replace(/^(www|m|mobile)\./, '');
        } catch (e) {
            return '';
        }
    }

    function hostIs(host, domain) {
        return host === domain || host.slice(-(domain.length + 1)) === '.' + domain;
    }

    function platformOf(href, footer) {
        var host = hostOf(href);
        var f = (footer || '').trim().toLowerCase();
        if (
            hostIs(host, 'x.com') || hostIs(host, 'twitter.com') ||
            hostIs(host, 'fxtwitter.com') || hostIs(host, 'fixupx.com') ||
            hostIs(host, 'vxtwitter.com') || hostIs(host, 'fixvx.com') ||
            hostIs(host, 'twittpr.com') || f === 'x (formerly twitter)'
        ) {
            return {kind: 'x', label: 'X'};
        }
        if (hostIs(host, 'reddit.com') || host === 'redd.it' || f === 'reddit') {
            return {kind: 'reddit', label: 'Reddit'};
        }
        if (hostIs(host, 'instagram.com') || host === 'instagr.am' || f === 'instagram') {
            return {kind: 'instagram', label: 'Instagram'};
        }
        if (hostIs(host, 'youtube.com') || host === 'youtu.be' || hostIs(host, 'youtube-nocookie.com') || f === 'youtube') {
            return {kind: 'youtube', label: 'YouTube'};
        }
        if (hostIs(host, 'tiktok.com') || f === 'tiktok') {
            return {kind: 'tiktok', label: 'TikTok'};
        }
        if (hostIs(host, 'babylonbee.com') || f === 'babylon bee' || f === 'the babylon bee') {
            return {kind: 'babylonbee', label: 'Babylon Bee'};
        }
        if (hostIs(host, 'notthebee.com') || f === 'not the bee') {
            return {kind: 'notthebee', label: 'Not the Bee'};
        }
        if (hostIs(host, 'facebook.com') || hostIs(host, 'fb.watch') || hostIs(host, 'fb.me') || f === 'facebook') {
            return {kind: 'facebook', label: 'Facebook'};
        }
        var label = (footer || '').trim() || host || 'Link';
        return {kind: 'web', label: label};
    }

    function makeRibbon(platform, color) {
        var r = document.createElement('div');
        r.className = RIBBON_CLASS;
        r.setAttribute('data-gb-mmsocial', platform.kind);
        r.setAttribute('aria-hidden', 'true');
        if (color) {
            r.style.background = color;
        }
        var svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
        svg.setAttribute('viewBox', '0 0 24 24');
        var p = document.createElementNS('http://www.w3.org/2000/svg', 'path');
        p.setAttribute('d', ICONS[platform.kind] || ICONS.web);
        svg.appendChild(p);
        var span = document.createElement('span');
        span.textContent = platform.label;
        r.appendChild(svg);
        r.appendChild(span);
        return r;
    }

    function cardColor(container) {
        if (container && container.style && typeof container.style.getPropertyValue === 'function') {
            var accent = container.style.getPropertyValue('--mm-blocks-accent-color');
            if (accent && accent.trim()) {
                return accent.trim();
            }
        }
        var c = container.style && container.style.borderLeftColor;
        if (c) {
            return c;
        }
        try {
            return window.getComputedStyle(container).borderLeftColor;
        } catch (e) {
            return '';
        }
    }

    function directChildByClass(parent, cls) {
        if (!parent || !parent.children) {
            return null;
        }
        for (var i = 0; i < parent.children.length; i++) {
            var ch = parent.children[i];
            if (ch.classList && ch.classList.contains(cls)) {
                return ch;
            }
        }
        return null;
    }

    function isBlocksCard(el) {
        return !!(el && el.classList && el.classList.contains('mm-blocks-container'));
    }

    function cardTitleLink(el) {
        if (!el) {
            return null;
        }
        if (isBlocksCard(el)) {
            if (el.children) {
                for (var i = 0; i < el.children.length; i++) {
                    var ch = el.children[i];
                    if (ch.classList && ch.classList.contains('mm-blocks-text')) {
                        var strongLink = ch.querySelector('strong > a[href]');
                        if (strongLink) {
                            return strongLink;
                        }
                        var anyLink = ch.querySelector('a[href]');
                        if (anyLink) {
                            return anyLink;
                        }
                        break;
                    }
                }
            }
            return el.querySelector('.mm-blocks-text strong > a[href]');
        }
        return el.querySelector('a.attachment__title-link');
    }

    function cardFooterText(el) {
        if (!el) {
            return '';
        }
        if (isBlocksCard(el)) {
            var last = el.lastElementChild;
            if (last && last.classList && last.classList.contains('mm-blocks-text--subtle') && last.classList.contains('mm-blocks-text--small')) {
                return last.textContent || '';
            }
            return '';
        }
        var footerEl = el.querySelector('.attachment__footer-container');
        return footerEl ? (footerEl.textContent || '') : '';
    }

    function decorate(attachment, info) {
        try {
            var blocks = isBlocksCard(attachment);
            var content = blocks ? attachment : attachment.querySelector('.attachment__content');
            var container = blocks ? attachment : (directChildByClass(content, 'attachment__container') || (content && content.querySelector('.attachment__container')));
            if (!content || !container) {
                return;
            }
            var titleLink = cardTitleLink(attachment);
            var href = info.url || (titleLink ? titleLink.getAttribute('href') : '') || '';
            var footer = cardFooterText(attachment);
            var platform = platformOf(href, footer);
            var color = cardColor(container);
            var ribbon = directChildByClass(content, RIBBON_CLASS);
            if (!ribbon) {
                ribbon = makeRibbon(platform, color);
                content.insertBefore(ribbon, content.firstChild);
            } else {
                if (ribbon.getAttribute('data-gb-mmsocial') !== platform.kind) {
                    ribbon.setAttribute('data-gb-mmsocial', platform.kind);
                    var path = ribbon.querySelector('svg path');
                    if (path) {
                        path.setAttribute('d', ICONS[platform.kind] || ICONS.web);
                    }
                }
                var span = ribbon.querySelector('span');
                if (span && span.textContent !== platform.label) {
                    span.textContent = platform.label;
                }
                if (color && ribbon.style.background !== color) {
                    ribbon.style.background = color;
                }
            }
            if (!content.classList.contains(CARD_CLASS)) {
                content.classList.add(CARD_CLASS);
            }
        } catch (e) { /* isolate per-card error */ }
    }

    function undecorate(attachment) {
        try {
            var content = isBlocksCard(attachment)
                ? (attachment.classList.contains(CARD_CLASS) ? attachment : null)
                : attachment.querySelector('.attachment__content.' + CARD_CLASS);
            if (!content) {
                return;
            }
            content.classList.remove(CARD_CLASS);
            var ribbon = directChildByClass(content, RIBBON_CLASS);
            if (ribbon && ribbon.parentNode) {
                ribbon.parentNode.removeChild(ribbon);
            }
        } catch (e) { /* isolate per-card error */ }
    }

    // Live store reference + post cache: postId -> {marker: string|null, urls: string[], updateAt: number}
    var storeRef = null;
    var storeUnsub = null;
    var cache = {};
    var pending = {};
    var fetchState = {};
    var retryTimers = {};

    function parseMarker(post) {
        var raw = post && post.props ? (post.props[MARKER_PROP] || post.props[LEGACY_MARKER_PROP]) : null;
        var updateAt = (post && typeof post.update_at === 'number') ? post.update_at : 0;
        if (typeof raw !== 'string' || raw === '') {
            return {marker: null, urls: [], updateAt: updateAt};
        }
        var urls = [];
        try {
            var parsed = JSON.parse(raw);
            if (Array.isArray(parsed)) {
                urls = parsed.filter(function (u) { return typeof u === 'string' && u.trim() !== ''; });
            }
        } catch (e) {
            urls = [];
        }
        return {marker: raw, urls: urls, updateAt: updateAt};
    }

    function clearRetryTimer(postId) {
        if (retryTimers[postId]) {
            clearTimeout(retryTimers[postId]);
            delete retryTimers[postId];
        }
    }

    function notePost(post) {
        if (!post || !post.id) {
            return;
        }
        var parsed = parseMarker(post);
        var prev = cache[post.id];
        // Never let an older snapshot (e.g. initial posted event) overwrite a newer marker.
        if (prev && prev.urls.length > 0 && parsed.urls.length === 0 && parsed.updateAt > 0 && prev.updateAt > parsed.updateAt) {
            return;
        }
        cache[post.id] = parsed;
        if (parsed.urls.length > 0) {
            clearRetryTimer(post.id);
        }
    }

    function getStorePost(postId) {
        if (!storeRef || typeof storeRef.getState !== 'function') {
            return null;
        }
        try {
            var state = storeRef.getState();
            return state && state.entities && state.entities.posts && state.entities.posts.posts
                ? state.entities.posts.posts[postId] || null
                : null;
        } catch (e) {
            return null;
        }
    }

    function getPostEntry(postId) {
        var storePost = getStorePost(postId);
        if (storePost) {
            var fromStore = parseMarker(storePost);
            if (fromStore.urls.length > 0) {
                cache[postId] = fromStore;
                clearRetryTimer(postId);
                return fromStore;
            }
            var cached = cache[postId];
            if (cached && cached.urls.length > 0) {
                if (fromStore.updateAt > cached.updateAt && fromStore.updateAt > 0) {
                    cache[postId] = fromStore;
                    return fromStore;
                }
                return cached;
            }
            cache[postId] = fromStore;
            return fromStore;
        }
        return cache[postId] || null;
    }

    function maybeFetchPost(postId) {
        if (!postId || pending[postId]) {
            return;
        }
        var st = fetchState[postId] || {attempts: 0, lastAt: 0};
        if (st.attempts >= MAX_FETCH_ATTEMPTS) {
            return;
        }
        var now = Date.now();
        var elapsed = now - st.lastAt;
        if (st.lastAt > 0 && elapsed < FETCH_COOLDOWN_MS) {
            if (!retryTimers[postId]) {
                retryTimers[postId] = setTimeout(function () {
                    delete retryTimers[postId];
                    schedule();
                }, FETCH_COOLDOWN_MS - elapsed + 50);
            }
            return;
        }
        pending[postId] = true;
        st.attempts += 1;
        st.lastAt = now;
        fetchState[postId] = st;
        fetch('/api/v4/posts/' + encodeURIComponent(postId), {
            credentials: 'same-origin',
            headers: {'X-Requested-With': 'XMLHttpRequest'}
        }).
            then(function (res) { return res.ok ? res.json() : null; }).
            then(function (post) {
                pending[postId] = false;
                if (post) {
                    notePost(post);
                    var entry = cache[postId];
                    if (entry && entry.urls.length > 0) {
                        schedule();
                        return;
                    }
                }
                // If still no marker on attempt 1, schedule one bounded follow-up check.
                if (st.attempts < MAX_FETCH_ATTEMPTS && !retryTimers[postId]) {
                    retryTimers[postId] = setTimeout(function () {
                        delete retryTimers[postId];
                        schedule();
                    }, FETCH_COOLDOWN_MS);
                }
            }).
            catch(function () { pending[postId] = false; });
    }

    function normalize(u) {
        return (u || '').trim();
    }

    function canonicalize(u) {
        var s = normalize(u);
        if (!s) {
            return '';
        }
        try {
            var parsed = new URL(s, window.location.href);
            var pathname = parsed.pathname.replace(/\/+$/, '') || '/';
            return parsed.protocol.toLowerCase() + '//' + parsed.host.toLowerCase() + pathname + parsed.search + parsed.hash;
        } catch (e) {
            return s.replace(/\/+$/, '');
        }
    }

    function urlsMatch(markerUrl, renderedHref) {
        var a = normalize(markerUrl);
        var b = normalize(renderedHref);
        if (!a || !b) {
            return false;
        }
        if (a === b) {
            return true;
        }
        try {
            if (decodeURI(a) === decodeURI(b)) {
                return true;
            }
        } catch (e) { /* ignore */ }
        var ca = canonicalize(a);
        var cb = canonicalize(b);
        if (ca === cb) {
            return true;
        }
        try {
            if (decodeURI(ca) === decodeURI(cb)) {
                return true;
            }
        } catch (e) { /* ignore */ }
        return false;
    }

    function extractPostIdFromString(s) {
        if (!s || typeof s !== 'string') {
            return '';
        }
        if (s.indexOf(LIST_PREFIX) === 0) {
            var rest = s.slice(LIST_PREFIX.length);
            if (rest) {
                return rest;
            }
        }
        var m = ANCESTOR_ID_RE.exec(s);
        if (m) {
            return m[1];
        }
        var bm = BODY_ID_RE.exec(s);
        if (bm) {
            return bm[1];
        }
        var tail = /[_-]([a-z0-9]{26})$/.exec(s);
        if (tail) {
            return tail[1];
        }
        return '';
    }

    function findPostIdForAttachment(att) {
        try {
            // 1. Walk ancestors for messageAttachmentList_<id>, post_<id>, rhsPost_<id>, searchResult_<id>, or data-post-id.
            var el = att.parentElement;
            var postRoot = null;
            var depth = 0;
            while (el && el !== document.body && el !== document.documentElement && depth < 16) {
                if (el.id) {
                    var fromId = extractPostIdFromString(el.id);
                    if (fromId) {
                        return fromId;
                    }
                }
                if (el.getAttribute) {
                    var dataId = el.getAttribute('data-post-id') || el.getAttribute('data-postid');
                    if (dataId && POST_ID_RE.test(dataId)) {
                        return dataId;
                    }
                }
                if (!postRoot && el.classList && (el.classList.contains('post') || el.classList.contains('search-item__container') || el.getAttribute('data-testid') === 'postView')) {
                    postRoot = el;
                }
                el = el.parentElement;
                depth += 1;
            }
            // 2. Fall back to postMessageText_<id> / rhsPostMessageText_<id> / messageAttachmentList_<id> inside the nearest post container.
            if (postRoot) {
                var idNode = postRoot.querySelector('[id^="messageAttachmentList_"], [id^="postMessageText_"], [id^="rhsPostMessageText_"], [id^="post_"], [id^="rhsPost_"]');
                if (idNode && idNode.id) {
                    var fromDesc = extractPostIdFromString(idNode.id);
                    if (fromDesc) {
                        return fromDesc;
                    }
                }
            }
        } catch (e) { /* ignore */ }
        return '';
    }

    function applyAttachmentsForPost(postId, attachments) {
        if (!postId || !attachments || !attachments.length) {
            return;
        }
        var entry = getPostEntry(postId);
        if (!entry || !entry.urls.length) {
            maybeFetchPost(postId);
            if (!entry) {
                return;
            }
        }
        var groups = [];
        var groupParents = [];
        for (var g = 0; g < attachments.length; g++) {
            var a = attachments[g];
            var parentKey = (a.closest && a.closest('.attachment__list, .mm-blocks')) || a.parentElement || document;
            var idx = groupParents.indexOf(parentKey);
            if (idx === -1) {
                idx = groupParents.length;
                groupParents.push(parentKey);
                groups.push([]);
            }
            groups[idx].push(a);
        }
        for (var gr = 0; gr < groups.length; gr++) {
            var listAtts = groups[gr];
            var used = {};
            for (var i = 0; i < listAtts.length; i++) {
                try {
                    var att = listAtts[i];
                    var link = cardTitleLink(att);
                    var href = link ? normalize(link.getAttribute('href')) : '';
                    var match = -1;
                    if (entry.urls.length && href) {
                        for (var j = 0; j < entry.urls.length; j++) {
                            if (!used[j] && urlsMatch(entry.urls[j], href)) {
                                match = j;
                                break;
                            }
                        }
                    }
                    if (match !== -1) {
                        used[match] = true;
                        decorate(att, {url: entry.urls[match]});
                    } else {
                        undecorate(att);
                    }
                } catch (e) { /* isolate per-card error */ }
            }
        }
    }

    function collectAttachmentsForPostId(postId) {
        var found = [];
        var seen = [];
        function add(el) {
            if (el && seen.indexOf(el) === -1) {
                seen.push(el);
                found.push(el);
            }
        }
        try {
            var lists = document.querySelectorAll('[id="' + LIST_PREFIX + postId + '"]');
            for (var i = 0; i < lists.length; i++) {
                var children = lists[i].querySelectorAll(CARD_SELECTOR);
                for (var j = 0; j < children.length; j++) {
                    add(children[j]);
                }
            }
            var containers = document.querySelectorAll(
                '[id="post_' + postId + '"], [id="rhsPost_' + postId + '"], [id="searchResult_' + postId + '"]'
            );
            for (var k = 0; k < containers.length; k++) {
                var atts = containers[k].querySelectorAll(CARD_SELECTOR);
                for (var m = 0; m < atts.length; m++) {
                    add(atts[m]);
                }
            }
            var msgNodes = document.querySelectorAll(
                '[id="postMessageText_' + postId + '"], [id="rhsPostMessageText_' + postId + '"]'
            );
            for (var n = 0; n < msgNodes.length; n++) {
                var root = msgNodes[n].closest ? msgNodes[n].closest('.post, .search-item__container, [data-testid="postView"]') : null;
                if (root) {
                    var rAtts = root.querySelectorAll(CARD_SELECTOR);
                    for (var q = 0; q < rAtts.length; q++) {
                        add(rAtts[q]);
                    }
                }
            }
        } catch (e) { /* ignore */ }
        return found;
    }

    function applyPost(postId) {
        if (!postId) {
            return;
        }
        try {
            var storePost = getStorePost(postId);
            if (storePost) {
                notePost(storePost);
            }
            var attachments = collectAttachmentsForPostId(postId);
            if (attachments.length) {
                applyAttachmentsForPost(postId, attachments);
            }
        } catch (e) { /* isolate per-post error */ }
    }

    function scan() {
        try {
            injectStyle();
            var allAttachments = document.querySelectorAll(CARD_SELECTOR);
            if (!allAttachments.length) {
                return;
            }
            var byPost = {};
            var postIds = [];
            for (var i = 0; i < allAttachments.length; i++) {
                try {
                    var att = allAttachments[i];
                    var postId = findPostIdForAttachment(att);
                    if (!postId) {
                        continue;
                    }
                    if (!byPost[postId]) {
                        byPost[postId] = [];
                        postIds.push(postId);
                    }
                    byPost[postId].push(att);
                } catch (e) { /* isolate per-card error */ }
            }
            for (var j = 0; j < postIds.length; j++) {
                try {
                    applyAttachmentsForPost(postIds[j], byPost[postIds[j]]);
                } catch (e) { /* isolate per-post error */ }
            }
        } catch (e) { /* ignore */ }
    }

    var scheduled = false;
    var rafId = null;
    var fallbackTimer = null;

    function runScan() {
        scheduled = false;
        if (rafId !== null && typeof window.cancelAnimationFrame === 'function') {
            window.cancelAnimationFrame(rafId);
            rafId = null;
        }
        if (fallbackTimer !== null) {
            clearTimeout(fallbackTimer);
            fallbackTimer = null;
        }
        scan();
    }

    function schedule() {
        if (scheduled) {
            return;
        }
        scheduled = true;
        if (typeof window.requestAnimationFrame === 'function') {
            rafId = window.requestAnimationFrame(runScan);
        }
        // Always pair with a short setTimeout fallback so backgrounded Electron windows never starve scan().
        fallbackTimer = setTimeout(runScan, 50);
    }

    function makeAttachmentHookComponent() {
        return function GbMmsocialAttachmentHook(props) {
            var postId = props && props.postId ? String(props.postId) : '';
            var React = window.React;
            if (React && typeof React.useEffect === 'function') {
                React.useEffect(function () {
                    if (postId) {
                        applyPost(postId);
                    }
                    schedule();
                });
            } else {
                if (postId) {
                    applyPost(postId);
                }
                schedule();
            }
            return null;
        };
    }

    var observer = null;
    var registeredComponentId = null;
    var registryRef = null;

    var Plugin = function () {};
    Plugin.prototype.initialize = function (registry, store) {
        injectStyle();
        registryRef = registry || null;
        storeRef = store || null;
        if (storeRef && typeof storeRef.getState === 'function') {
            try {
                var posts = storeRef.getState().entities.posts.posts;
                Object.keys(posts || {}).forEach(function (id) { notePost(posts[id]); });
            } catch (e) { /* fall back to live store + API lookups */ }
        }
        if (storeRef && typeof storeRef.subscribe === 'function') {
            try {
                storeUnsub = storeRef.subscribe(function () { schedule(); });
            } catch (e) { storeUnsub = null; }
        }
        if (registryRef && typeof registryRef.registerPostMessageAttachmentComponent === 'function') {
            try {
                registeredComponentId = registryRef.registerPostMessageAttachmentComponent(makeAttachmentHookComponent());
            } catch (e) { registeredComponentId = null; }
        }
        var target = document.body || document.documentElement;
        if (target && typeof MutationObserver === 'function') {
            try {
                observer = new MutationObserver(function () { schedule(); });
                observer.observe(target, {childList: true, subtree: true});
            } catch (e) { observer = null; }
        }
        schedule();
    };
    Plugin.prototype.uninitialize = function () {
        if (rafId !== null && typeof window.cancelAnimationFrame === 'function') {
            window.cancelAnimationFrame(rafId);
            rafId = null;
        }
        if (fallbackTimer !== null) {
            clearTimeout(fallbackTimer);
            fallbackTimer = null;
        }
        scheduled = false;
        if (observer) {
            observer.disconnect();
            observer = null;
        }
        if (registeredComponentId && registryRef && typeof registryRef.unregisterComponent === 'function') {
            try { registryRef.unregisterComponent(registeredComponentId); } catch (e) { /* ignore */ }
            registeredComponentId = null;
        }
        registryRef = null;
        if (storeUnsub) {
            try { storeUnsub(); } catch (e) { /* ignore */ }
            storeUnsub = null;
        }
        storeRef = null;
        Object.keys(retryTimers).forEach(clearRetryTimer);
        var atts = document.querySelectorAll(CARD_SELECTOR);
        for (var i = 0; i < atts.length; i++) {
            undecorate(atts[i]);
        }
        var s = document.getElementById(STYLE_ID);
        if (s && s.parentNode) {
            s.parentNode.removeChild(s);
        }
    };

    window.registerPlugin(PLUGIN_ID, {
        initialize: function (registry, store) {
            var p = new Plugin();
            p.initialize(registry, store);
            this._p = p;
        },
        uninitialize: function () {
            if (this._p) {
                this._p.uninitialize();
            }
        }
    });
}());
