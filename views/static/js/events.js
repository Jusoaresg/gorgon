(function () {
    'use strict';

    var WS_URL = (location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/v1/ws';

    var TRACKING_CLASSES = ['wanted', 'missing', 'skipped', 'snatched', 'downloaded'];

    var TRACKING_LABELS = {
        wanted: 'Wanted',
        missing: 'Missing',
        skipped: 'Skipped',
        snatched: 'Snatched',
        downloaded: 'Downloaded'
    };

    function removeTrackingClasses(el) {
        TRACKING_CLASSES.forEach(function (cls) {
            el.classList.remove(cls);
        });
    }

    function applyTracking(el, tracking) {
        removeTrackingClasses(el);
        if (TRACKING_CLASSES.indexOf(tracking) !== -1) {
            el.classList.add(tracking);
        }
    }

    function updateEpisode(episodeId, tracking, infoUrl) {
        var targets = document.querySelectorAll('[data-episode-id="' + episodeId + '"]');
        targets.forEach(function (target) {
            if (target.classList.contains('episode-card')) {
                applyTracking(target, tracking);

                var badge = target.querySelector('.status-badge');
                if (badge) {
                    applyTracking(badge, tracking);
                    badge.setAttribute('data-tracking', tracking);
                    var labelEl = badge.querySelector('.gaze-chip-label');
                    if (labelEl) {
                        labelEl.textContent = tracking;
                    } else {
                        badge.textContent = tracking;
                    }
                    var iconEl = badge.querySelector('.gaze-chip-icon');
                    if (iconEl) {
                        iconEl.innerHTML = tracking === 'skipped' ? EYE_CLOSED_SVG : EYE_OPEN_SVG;
                    }
                    if (tracking === 'skipped') {
                        badge.title = 'Click to watch (Wanted)';
                    } else if (tracking === 'downloaded' || tracking === 'snatched') {
                        badge.title = 'Click to manage tracking';
                    } else {
                        badge.title = 'Click to skip (petrify)';
                    }
                }

                target.classList.toggle('is-petrified', tracking === 'skipped');

                if (tracking === 'downloaded') {
                    var seasonContainer = target.closest('.season-container');
                    var miniBar = seasonContainer ? seasonContainer.querySelector('.season-mini-bar') : null;
                    if (miniBar) {
                        miniBar.classList.remove('gorgon-gold-shimmer');
                        void miniBar.offsetWidth;
                        miniBar.classList.add('gorgon-gold-shimmer');
                    }
                }

                var deleteBtn = target.querySelector('.btn-delete');
                if (deleteBtn) {
                    deleteBtn.style.display = tracking === 'downloaded' ? 'flex' : 'none';
                }

                var searchActions = target.querySelectorAll('.js-search-actions');
                searchActions.forEach(function (btn) {
                    btn.style.display = tracking === 'downloaded' ? 'none' : 'flex';
                });

                var shouldShowRelease = (tracking === 'downloaded' || tracking === 'snatched') && infoUrl;
                var releaseLink = target.querySelector('.js-release-link');
                if (shouldShowRelease) {
                    if (!releaseLink) {
                        var actionButtons = target.querySelector('.action-buttons');
                        if (actionButtons) {
                            releaseLink = document.createElement('a');
                            releaseLink.className = 'btn-icon-sm btn-release js-release-link';
                            releaseLink.target = '_blank';
                            releaseLink.title = 'View Release';
                            releaseLink.innerHTML = RELEASE_ICON;
                            actionButtons.appendChild(releaseLink);
                        }
                    }
                    if (releaseLink) {
                        releaseLink.href = infoUrl;
                        releaseLink.style.display = 'flex';
                    }
                } else if (releaseLink) {
                    releaseLink.style.display = 'none';
                }
            }

            if (target.classList.contains('cal-card-track')) {
                applyTracking(target, tracking);
                var calLabel = TRACKING_LABELS[tracking] || tracking || 'Unknown';
                target.title = calLabel + ' — click to change status';
                target.setAttribute('aria-label', 'Status: ' + calLabel + '. Change status');
                var calEye = target.querySelector('.cal-track-eye');
                if (calEye) {
                    calEye.innerHTML = tracking === 'skipped' ? EYE_CLOSED_SVG : EYE_OPEN_SVG;
                }
                var calCard = target.closest('.cal-card');
                if (calCard) {
                    calCard.className = calCard.className.replace(/\bstatus-\S+/g, '').trim() + ' status-' + tracking;
                }
            }
        });
    }

    var TOAST_ICONS = {
        success: '<svg class="toast-icon" width="20" height="20" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M9 12l2 2 4-4m6 2a9 9 0 11-18 0 9 9 0 0118 0z"></path></svg>',
        error: '<svg class="toast-icon" width="20" height="20" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v4m0 4h.01M10.29 3.86L1.82 18a2 2 0 001.71 3h16.94a2 2 0 001.71-3L13.71 3.86a2 2 0 00-3.42 0z"></path></svg>',
        info: '<svg class="toast-icon" width="20" height="20" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z"></path></svg>'
    };

    var CLOSE_ICON = '<svg class="toast-close" width="18" height="18" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 18L18 6M6 6l12 12"></path></svg>';

    var RELEASE_ICON = '<svg width="16" height="16" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M10 6H6a2 2 0 00-2 2v10a2 2 0 002 2h10a2 2 0 002-2v-4M14 4h6m0 0v6m0-6L10 14"></path></svg>';
    var EYE_OPEN_SVG = '<svg width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.9" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" d="M2 12s3.8-6.5 10-6.5S22 12 22 12s-3.8 6.5-10 6.5S2 12 2 12z"/><circle cx="12" cy="12" r="2.5"/></svg>';
    var EYE_CLOSED_SVG = '<svg width="13" height="13" fill="none" stroke="currentColor" stroke-width="1.9" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" d="M13.875 18.825A10.05 10.05 0 0112 19c-4.478 0-8.268-2.943-9.543-7a9.97 9.97 0 011.563-3.029m5.858.908a3 3 0 114.243 4.243M9.878 9.878l4.242 4.242M3 3l18 18"/></svg>';

    window.handleGorgonGazeClick = function (btn) {
        if (!btn) return;
        var epId = parseInt(btn.getAttribute('data-episode-id'), 10);
        var current = (btn.getAttribute('data-tracking') || '').toLowerCase();
        if (!epId) return;

        // Safety guard: downloaded/snatched open the confirmation modal
        if (current === 'downloaded' || current === 'snatched') {
            if (window.htmx) {
                window.htmx.ajax('GET', '/front/episode/' + epId + '/modal/tracking', {
                    target: 'body',
                    swap: 'beforeend'
                });
            }
            return;
        }

        // 1-click direct toggle: skipped <-> wanted
        var next = current === 'skipped' ? 'wanted' : 'skipped';
        btn.disabled = true;
        fetch('/api/v1/database/show/episode/status', {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify({ episode_ids: [epId], tracking: next })
        })
            .then(function (resp) {
                if (resp.ok) {
                    updateEpisode(epId, next, '');
                }
            })
            .finally(function () {
                btn.disabled = false;
            });
    };

    function toastContainer() {
        var container = document.getElementById('toast-container');
        if (!container) {
            container = document.createElement('div');
            container.id = 'toast-container';
            document.body.appendChild(container);
        }
        container.classList.add('toast-container');
        return container;
    }

    var MAX_VISIBLE_TOASTS = 3;

    function isSearchStartMessage(msg) {
        if (!msg) return false;
        var lower = msg.toLowerCase();
        return lower.indexOf('search started') !== -1 || lower.indexOf('searching') !== -1;
    }

    function isSearchResultMessage(msg) {
        if (!msg) return false;
        var lower = msg.toLowerCase();
        return lower.indexOf('snatched') !== -1 || lower.indexOf('no results') !== -1 || lower.indexOf('search failed') !== -1;
    }

    function dismissToast(toast) {
        if (!toast || toast.classList.contains('toast-removing')) return;
        if (toast._dismissTimer) {
            clearTimeout(toast._dismissTimer);
            toast._dismissTimer = null;
        }
        toast.classList.add('toast-removing');
        toast.addEventListener('animationend', function () {
            if (toast.parentNode) toast.remove();
        }, { once: true });
        setTimeout(function () {
            if (toast.parentNode) toast.remove();
        }, 250);
    }

    function scheduleToastDismiss(toast, duration) {
        if (toast._dismissTimer) clearTimeout(toast._dismissTimer);
        toast._dismissTimer = setTimeout(function () {
            dismissToast(toast);
        }, duration);
    }

    function displayToast(message, type) {
        if (!message) return;
        type = type || 'info';

        var container = toastContainer();

        // 1. If this is a search started message, dismiss any existing search started toast
        if (isSearchStartMessage(message)) {
            var existingSearch = container.querySelectorAll('.toast[data-is-search="true"]:not(.toast-removing)');
            existingSearch.forEach(function (t) {
                dismissToast(t);
            });
        }

        // 2. If this is a search result message, dismiss any lingering search started toast
        if (isSearchResultMessage(message)) {
            var activeSearchToasts = container.querySelectorAll('.toast[data-is-search="true"]:not(.toast-removing)');
            activeSearchToasts.forEach(function (t) {
                dismissToast(t);
            });
        }

        // 3. Deduplication: If identical message is already visible, increment count badge and refresh timer
        var visibleToasts = container.querySelectorAll('.toast:not(.toast-removing)');
        for (var i = 0; i < visibleToasts.length; i++) {
            var existing = visibleToasts[i];
            if (existing.dataset.rawMessage === message) {
                var count = parseInt(existing.dataset.count || '1', 10) + 1;
                existing.dataset.count = count;

                var badge = existing.querySelector('.toast-badge');
                if (!badge) {
                    badge = document.createElement('span');
                    badge.className = 'toast-badge';
                    var targetHeader = existing.querySelector('.toast-title') || existing;
                    targetHeader.appendChild(badge);
                }
                badge.textContent = count + 'x';

                var prog = existing.querySelector('.toast-progress');
                if (prog) {
                    prog.style.animation = 'none';
                    void prog.offsetWidth;
                    prog.style.animation = '';
                }

                existing.classList.remove('toast-pulse');
                void existing.offsetWidth; // trigger reflow for pulse animation
                existing.classList.add('toast-pulse');

                var repeatDuration = type === 'error' ? 5000 : 2800;
                scheduleToastDismiss(existing, repeatDuration);
                return;
            }
        }

        // 4. Enforce stack limit (max 3 visible toasts)
        var currentVisible = container.querySelectorAll('.toast:not(.toast-removing)');
        while (currentVisible.length >= MAX_VISIBLE_TOASTS) {
            dismissToast(currentVisible[0]);
            currentVisible = container.querySelectorAll('.toast:not(.toast-removing)');
        }

        // 5. Create new toast element
        var autoDuration = type === 'error' ? 5000 : (type === 'success' ? 2800 : 3200);

        var toast = document.createElement('div');
        toast.className = 'toast toast-' + type;
        toast.dataset.rawMessage = message;
        toast.style.setProperty('--toast-duration', autoDuration + 'ms');
        if (isSearchStartMessage(message)) {
            toast.dataset.isSearch = 'true';
        }

        var iconBox = document.createElement('div');
        iconBox.className = 'toast-icon-box';
        iconBox.innerHTML = TOAST_ICONS[type] || TOAST_ICONS.info;

        var content = document.createElement('div');
        content.className = 'toast-content';

        var titleEl = document.createElement('div');
        titleEl.className = 'toast-title';

        // Split " — " if present (e.g. "S01E03 Pilot — Snatched")
        var sepIdx = message.indexOf(' — ');
        if (sepIdx !== -1) {
            var mainTitle = message.substring(0, sepIdx);
            var statusPart = message.substring(sepIdx + 3);

            var titleText = document.createElement('span');
            titleText.textContent = mainTitle;
            titleEl.appendChild(titleText);

            var statusPill = document.createElement('span');
            var pillClass = 'toast-status-pill ';
            var statusLower = statusPart.toLowerCase();
            if (statusLower.indexOf('snatched') !== -1) {
                pillClass += 'snatched';
            } else if (statusLower.indexOf('no results') !== -1 || statusLower.indexOf('not aired') !== -1) {
                pillClass += 'no-results';
            } else {
                pillClass += 'error';
            }
            statusPill.className = pillClass;
            statusPill.textContent = statusPart;
            titleEl.appendChild(statusPill);
        } else {
            titleEl.textContent = message;
        }

        content.appendChild(titleEl);

        var close = document.createElement('button');
        close.type = 'button';
        close.className = 'toast-close';
        close.title = 'Dismiss';
        close.innerHTML = CLOSE_ICON;
        close.addEventListener('click', function (e) {
            e.stopPropagation();
            dismissToast(toast);
        });

        var progress = document.createElement('div');
        progress.className = 'toast-progress';

        toast.appendChild(iconBox);
        toast.appendChild(content);
        toast.appendChild(close);
        toast.appendChild(progress);

        // Click anywhere on toast to dismiss
        toast.addEventListener('click', function () {
            dismissToast(toast);
        });

        // Hover pause / resume
        toast.addEventListener('mouseenter', function () {
            if (toast._dismissTimer) clearTimeout(toast._dismissTimer);
        });
        toast.addEventListener('mouseleave', function () {
            scheduleToastDismiss(toast, 2000);
        });

        container.appendChild(toast);
        scheduleToastDismiss(toast, autoDuration);
    }

    function handleAliasAdded(event) {
        if (!event.detail.successful) return;

        var form = event.detail.elt;
        var input = form.querySelector('input[name="alias"]');
        var alias = (input && input.value || '').trim();

        var data = {};
        try {
            data = JSON.parse(event.detail.xhr.response).data || {};
        } catch (e) {}

        var aliasId = data.id;
        if (!alias || !aliasId) return;

        var manager = form.closest('.modal-alias-manager');
        var list = manager.querySelector('.alias-manage-list');
        if (!list) {
            var empty = manager.querySelector('.text-secondary');
            if (empty) empty.remove();
            list = document.createElement('ul');
            list.className = 'alias-manage-list';
            manager.insertBefore(list, form);
        }

        var li = document.createElement('li');
        li.className = 'alias-manage-item';

        var name = document.createElement('span');
        name.textContent = alias;

        var del = document.createElement('button');
        del.className = 'btn-icon-sm btn-delete';
        del.title = 'Delete alias';
        del.innerHTML = '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-trash" viewBox="0 0 16 16"><path d="M5.5 5.5A.5.5 0 0 1 6 6v6a.5.5 0 0 1-1 0V6a.5.5 0 0 1 .5-.5m2.5 0a.5.5 0 0 1 .5.5v6a.5.5 0 0 1-1 0V6a.5.5 0 0 1 .5-.5m3 .5a.5.5 0 0 0-1 0v6a.5.5 0 0 0 1 0z"/><path d="M14.5 3a1 1 0 0 1-1 1H13v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V4h-.5a1 1 0 0 1-1-1V2a1 1 0 0 1 1-1H6a1 1 0 0 1 1-1h2a1 1 0 0 1 1 1h3.5a1 1 0 0 1 1 1zM4.118 4 4 4.059V13a1 1 0 0 0 1 1h6a1 1 0 0 0 1-1V4.059L11.882 4zM2.5 3h11V2h-11z"/></svg>';
        del.setAttribute('hx-delete', form.getAttribute('hx-post').replace(/\/alias$/, '/alias/' + aliasId));
        del.setAttribute('hx-swap', 'none');
        del.setAttribute('hx-confirm', 'Delete alias \'' + alias + '\'?');
        del.setAttribute('hx-on::after-request', 'showToast(event); if (event.detail.successful) this.closest(\'.alias-manage-item\').remove()');

        li.appendChild(name);
        li.appendChild(del);
        list.appendChild(li);
        htmx.process(li);

        if (input) input.value = '';
    }

    function showToast(event) {
        var message;
        var type = 'info';

        try {
            var response = JSON.parse(event.detail.xhr.response);
            var data = response.data;
            if (Array.isArray(data)) {
                data = data[0];
            }
            message = (data && data.toastMessage) || response.message || null;
        } catch (e) {
            message = null;
        }

        if (!message) {
            var status = event.detail.xhr.status;
            type = status >= 200 && status < 300 ? 'success' : 'error';
            message = type === 'success'
                ? 'Request successful'
                : status >= 500
                    ? 'Something went wrong on the server'
                    : 'Something went wrong';
        } else {
            type = event.detail.xhr.status >= 200 && event.detail.xhr.status < 300 ? 'success' : 'error';
        }

        displayToast(message, type);
    }

    function padEpisodeNumber(n) {
        return n < 10 ? '0' + n : '' + n;
    }

    function onSearchFinished(message) {
        var label = 'S' + message.season + 'E' + padEpisodeNumber(message.number);
        if (message.name) {
            label += ' ' + message.name;
        }
        switch (message.result) {
            case 'snatched':
                displayToast(label + ' — Snatched', 'success');
                break;
            case 'noResults':
                displayToast(label + ' — No results found', 'info');
                break;
            case 'manualPick':
                displayToast(label + ' — Kept the release you picked. Use interactive search to change it.', 'info');
                break;
            case 'notAired':
                displayToast(label + ' — Not aired yet', 'info');
                break;
            case 'error':
                displayToast(label + ' — Search failed', 'error');
                break;
        }
    }

    function connect() {
        var socket;
        try {
            socket = new WebSocket(WS_URL);
        } catch (e) {
            return;
        }

        socket.onmessage = function (event) {
            var message;
            try {
                message = JSON.parse(event.data);
            } catch (e) {
                return;
            }

            if (message && message.type === 'EpisodeTrackingUpdated') {
                updateEpisode(message.episodeID, message.tracking, message.infoUrl);
            }

            if (message && message.type === 'EpisodeSearchFinished') {
                onSearchFinished(message);
            }
        };

        socket.onclose = function () {
            setTimeout(connect, 3000);
        };

        socket.onerror = function () {
            socket.close();
        };
    }

    function addShowSearchPatternRow(pattern) {
        var container = document.getElementById('show-search-pattern-rows');
        if (!container) return;

        var row = document.createElement('div');
        row.className = 'search-pattern-row';

        var valueInput = document.createElement('input');
        valueInput.type = 'text';
        valueInput.className = 'search-pattern-value';
        valueInput.placeholder = '{alias} S{season:00}E{episode:00}...';
        valueInput.value = pattern || '';

        var removeBtn = document.createElement('button');
        removeBtn.type = 'button';
        removeBtn.className = 'btn-icon-sm btn-delete';
        removeBtn.title = 'Remove pattern';
        removeBtn.innerHTML = '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-trash" viewBox="0 0 16 16"><path d="M5.5 5.5A.5.5 0 0 1 6 6v6a.5.5 0 0 1-1 0V6a.5.5 0 0 1 .5-.5m2.5 0a.5.5 0 0 1 .5.5v6a.5.5 0 0 1-1 0V6a.5.5 0 0 1 .5-.5m3 .5a.5.5 0 0 0-1 0v6a.5.5 0 0 0 1 0z"/><path d="M14.5 3a1 1 0 0 1-1 1H13v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V4h-.5a1 1 0 0 1-1-1V2a1 1 0 0 1 1-1H6a1 1 0 0 1 1-1h2a1 1 0 0 1 1 1h3.5a1 1 0 0 1 1 1zM4.118 4 4 4.059V13a1 1 0 0 0 1 1h6a1 1 0 0 0 1-1V4.059L11.882 4zM2.5 3h11V2h-11z"/></svg>';
        removeBtn.addEventListener('click', function () { row.remove(); });

        row.appendChild(valueInput);
        row.appendChild(removeBtn);
        container.appendChild(row);
    }

    function collectShowSearchPatterns() {
        var patterns = [];
        document.querySelectorAll('#show-search-pattern-rows .search-pattern-row').forEach(function (row) {
            var value = row.querySelector('.search-pattern-value').value.trim();
            if (value) patterns.push(value);
        });
        return patterns;
    }

    function parsePositiveInt(value) {
        var n = parseInt(String(value || '').trim(), 10);
        return (!isNaN(n) && n > 0) ? n : 0;
    }

    function updateSeasonMappingsCount() {
        var badge = document.getElementById('mappings-section-count');
        if (!badge) return;
        badge.textContent = String(document.querySelectorAll('#show-season-mapping-rows .season-mapping-row').length);
    }

    function updateSeasonMappingPreview(row) {
        if (!row) return;
        var preview = row.querySelector('.season-mapping-preview');
        if (!preview) return;

        var tvSeason = parsePositiveInt(row.querySelector('.mapping-tvmaze-season').value);
        var startEp = parsePositiveInt(row.querySelector('.mapping-start-ep').value) || 1;
        var endEp = parsePositiveInt(row.querySelector('.mapping-end-ep').value);
        var relSeason = parsePositiveInt(row.querySelector('.mapping-release-season').value) || tvSeason;
        var relPart = parsePositiveInt(row.querySelector('.mapping-release-part').value);
        var relStart = parsePositiveInt(row.querySelector('.mapping-release-start-ep').value) || startEp;

        if (!tvSeason) {
            preview.textContent = 'Set TVMaze Season to preview mapping';
            return;
        }

        var leftRange = endEp > 0 ? ('E' + padEpisodeNumber(startEp) + '–' + padEpisodeNumber(endEp)) : ('E' + padEpisodeNumber(startEp) + '+');
        var offset = relStart - startEp;
        var rightEnd = endEp > 0 ? Math.max(relStart, endEp + offset) : 0;
        var rightRange = rightEnd > 0 ? ('Ep ' + padEpisodeNumber(relStart) + '–' + padEpisodeNumber(rightEnd)) : ('Ep ' + padEpisodeNumber(relStart) + '+');
        var partLabel = relPart > 0 ? (' Part ' + relPart) : '';

        preview.textContent = 'TVMaze S' + padEpisodeNumber(tvSeason) + leftRange + ' → Release S' + relSeason + partLabel + ' ' + rightRange;
    }

    function refreshSeasonMappingPreviews() {
        document.querySelectorAll('#show-season-mapping-rows .season-mapping-row').forEach(function (row) {
            updateSeasonMappingPreview(row);
        });
        updateSeasonMappingsCount();
    }

    function removeShowSeasonMappingRow(btn) {
        var row = btn && btn.closest('.season-mapping-row');
        if (row) row.remove();
        updateSeasonMappingsCount();
    }

    function addShowSeasonMappingRow(mapping) {
        var container = document.getElementById('show-season-mapping-rows');
        if (!container) return;

        var m = mapping || {};
        var row = document.createElement('div');
        row.className = 'season-mapping-row';

        var header = document.createElement('div');
        header.className = 'season-mapping-header';

        var preview = document.createElement('span');
        preview.className = 'season-mapping-preview';

        var removeBtn = document.createElement('button');
        removeBtn.type = 'button';
        removeBtn.className = 'btn-icon-sm btn-delete';
        removeBtn.title = 'Remove mapping';
        removeBtn.innerHTML = '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16" fill="currentColor" class="bi bi-trash" viewBox="0 0 16 16"><path d="M5.5 5.5A.5.5 0 0 1 6 6v6a.5.5 0 0 1-1 0V6a.5.5 0 0 1 .5-.5m2.5 0a.5.5 0 0 1 .5.5v6a.5.5 0 0 1-1 0V6a.5.5 0 0 1 .5-.5m3 .5a.5.5 0 0 0-1 0v6a.5.5 0 0 0 1 0z"/><path d="M14.5 3a1 1 0 0 1-1 1H13v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V4h-.5a1 1 0 0 1-1-1V2a1 1 0 0 1 1-1H6a1 1 0 0 1 1-1h2a1 1 0 0 1 1 1h3.5a1 1 0 0 1 1 1zM4.118 4 4 4.059V13a1 1 0 0 0 1 1h6a1 1 0 0 0 1-1V4.059L11.882 4zM2.5 3h11V2h-11z"/></svg>';
        removeBtn.addEventListener('click', function () { removeShowSeasonMappingRow(removeBtn); });

        header.appendChild(preview);
        header.appendChild(removeBtn);

        var grid = document.createElement('div');
        grid.className = 'season-mapping-grid';

        function makeField(labelText, cls, val, placeholder, minVal) {
            var label = document.createElement('label');
            label.className = 'mapping-field';
            var span = document.createElement('span');
            span.textContent = labelText;
            var inp = document.createElement('input');
            inp.type = 'number';
            inp.min = String(minVal);
            inp.className = cls;
            if (placeholder) inp.placeholder = placeholder;
            if (val !== undefined && val !== null && val !== '' && val !== 0) inp.value = String(val);
            inp.addEventListener('input', function () { updateSeasonMappingPreview(row); });
            label.appendChild(span);
            label.appendChild(inp);
            return label;
        }

        grid.appendChild(makeField('TVMaze Season', 'mapping-tvmaze-season', m.tvmaze_season || 2, '2', 1));
        grid.appendChild(makeField('From Ep', 'mapping-start-ep', m.start_episode || 13, '1', 1));
        grid.appendChild(makeField('To Ep (opt)', 'mapping-end-ep', m.end_episode || '', '∞', 1));
        grid.appendChild(makeField('Release Season', 'mapping-release-season', m.release_season || '', 'same', 1));
        grid.appendChild(makeField('Release Part', 'mapping-release-part', m.release_part || 2, 'none', 0));
        grid.appendChild(makeField('Release Start Ep', 'mapping-release-start-ep', m.release_start_episode || 1, 'same', 1));

        var patternWrap = document.createElement('div');
        patternWrap.className = 'season-mapping-pattern';
        var patternInput = document.createElement('input');
        patternInput.type = 'text';
        patternInput.className = 'mapping-search-pattern';
        patternInput.placeholder = 'Optional custom query (e.g. {alias} {season:ord} Season Part {part} - {episode:00})';
        patternInput.value = m.search_pattern || '';
        patternWrap.appendChild(patternInput);

        row.appendChild(header);
        row.appendChild(grid);
        row.appendChild(patternWrap);
        container.appendChild(row);

        updateSeasonMappingPreview(row);
        updateSeasonMappingsCount();
    }

    function collectShowSeasonMappings() {
        var mappings = [];
        document.querySelectorAll('#show-season-mapping-rows .season-mapping-row').forEach(function (row) {
            var tvSeason = parsePositiveInt(row.querySelector('.mapping-tvmaze-season').value);
            if (!tvSeason) return;
            mappings.push({
                tvmaze_season: tvSeason,
                start_episode: parsePositiveInt(row.querySelector('.mapping-start-ep').value) || 1,
                end_episode: parsePositiveInt(row.querySelector('.mapping-end-ep').value),
                release_season: parsePositiveInt(row.querySelector('.mapping-release-season').value),
                release_part: parsePositiveInt(row.querySelector('.mapping-release-part').value),
                release_start_episode: parsePositiveInt(row.querySelector('.mapping-release-start-ep').value),
                search_pattern: (row.querySelector('.mapping-search-pattern').value || '').trim()
            });
        });
        return mappings;
    }

    function saveShowSettings(form) {
        var showId = form.dataset.showId;
        if (!showId) return;

        var profileId = form.querySelector('[name=filter_profile_id]').value;
        var showTypeEl = form.querySelector('[name=show_type]');
        var showType = showTypeEl ? showTypeEl.value : 'standard';
        var payload = {
            filter_profile_id: profileId ? parseInt(profileId, 10) : null,
            show_type: showType,
            use_aliases: form.querySelector('[name=use_aliases]').checked,
            only_latin: form.querySelector('[name=only_latin]').checked,
            search_patterns: collectShowSearchPatterns(),
            season_mappings: collectShowSeasonMappings()
        };

        fetch('/api/v1/database/show-settings/' + showId, {
            method: 'PUT',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(payload)
        })
            .then(function (resp) {
                return resp.json().then(function (body) { return { ok: resp.ok, body: body }; });
            })
            .then(function (result) {
                if (result.ok) {
                    displayToast((result.body && result.body.message) || 'Settings saved', 'success');
                    var container = form.closest('#modal-container');
                    if (container) container.remove();
                } else {
                    displayToast((result.body && result.body.message) || 'Failed to save settings', 'error');
                }
            })
            .catch(function () {
                displayToast('Failed to save settings', 'error');
            });
    }

    document.addEventListener('submit', function (event) {
        var form = event.target;
        if (form && form.id === 'edit-show-form') {
            event.preventDefault();
            saveShowSettings(form);
        }
    });

    function initSidebar() {
        var toggleBtn = document.getElementById('mobile-menu-toggle');
        var closeBtn = document.getElementById('sidebar-close-btn');
        var overlay = document.getElementById('mobile-overlay');
        var sidebar = document.getElementById('sidebar');

        function openSidebar() {
            document.body.classList.add('sidebar-open');
            if (sidebar) sidebar.classList.add('active');
            if (toggleBtn) toggleBtn.setAttribute('aria-expanded', 'true');
        }

        function closeSidebar() {
            document.body.classList.remove('sidebar-open');
            if (sidebar) sidebar.classList.remove('active');
            if (toggleBtn) toggleBtn.setAttribute('aria-expanded', 'false');
        }

        function toggleSidebar(e) {
            if (e) e.stopPropagation();
            if (document.body.classList.contains('sidebar-open')) {
                closeSidebar();
            } else {
                openSidebar();
            }
        }

        if (toggleBtn) {
            toggleBtn.addEventListener('click', toggleSidebar);
        }

        if (closeBtn) {
            closeBtn.addEventListener('click', function (e) {
                e.stopPropagation();
                closeSidebar();
            });
        }

        if (overlay) {
            overlay.addEventListener('click', function () {
                closeSidebar();
            });
        }

        // Close when clicking any menu link
        document.querySelectorAll('.sidebar-menu a').forEach(function (link) {
            link.addEventListener('click', function () {
                closeSidebar();
            });
        });

        // Close on Escape key
        document.addEventListener('keydown', function (e) {
            if (e.key === 'Escape' && document.body.classList.contains('sidebar-open')) {
                closeSidebar();
            }
        });

        // Close on resize if viewport expands beyond the drawer breakpoint, and
        // suppress the drawer transition while resizing so it doesn't flash.
        var resizeTimer = null;
        window.addEventListener('resize', function () {
            document.body.classList.add('is-resizing');
            clearTimeout(resizeTimer);
            resizeTimer = setTimeout(function () {
                document.body.classList.remove('is-resizing');
            }, 250);
            if (window.innerWidth > 1024 && document.body.classList.contains('sidebar-open')) {
                closeSidebar();
            }
        });

        // Close on HTMX history/navigation
        document.body.addEventListener('htmx:historyRestore', closeSidebar);
        document.body.addEventListener('htmx:afterSwap', function (e) {
            if (e.detail && e.detail.target && e.detail.target.closest && e.detail.target.closest('.main-content')) {
                closeSidebar();
            }
            initTimezoneSelect();
        });
    }

    function initTimezoneSelect() {
        var wrapper = document.getElementById('tz-select-wrapper');
        if (!wrapper || wrapper.dataset.initialized === 'true') {
            return;
        }
        wrapper.dataset.initialized = 'true';

        var hiddenInput = document.getElementById('timezone');
        var trigger = document.getElementById('tz-select-trigger');
        var triggerLabel = document.getElementById('tz-trigger-label');
        var triggerBadge = document.getElementById('tz-trigger-badge');
        var dropdown = document.getElementById('tz-dropdown');
        var searchInput = document.getElementById('tz-search-input');
        var searchClear = document.getElementById('tz-search-clear');
        var optionsList = document.getElementById('tz-options-list');

        if (!hiddenInput || !trigger || !dropdown || !searchInput || !optionsList) {
            return;
        }

        var systemTz = wrapper.dataset.systemTz || 'Local';
        var currentTz = hiddenInput.value || '';

        function getTzOffset(tz) {
            if (!tz) return '';
            try {
                var now = new Date();
                var formatter = new Intl.DateTimeFormat('en-US', {
                    timeZone: tz,
                    timeZoneName: 'shortOffset'
                });
                var parts = formatter.formatToParts(now);
                var p = parts.find(function (part) { return part.type === 'timeZoneName'; });
                return p ? p.value.replace('GMT', 'UTC') : '';
            } catch (e) {
                return '';
            }
        }

        function getTzCity(tz) {
            if (!tz) return '';
            var slashIdx = tz.lastIndexOf('/');
            if (slashIdx !== -1) {
                return tz.substring(slashIdx + 1).replace(/_/g, ' ');
            }
            return tz;
        }

        var comprehensiveTzs = [
            // Americas
            'America/Adak', 'America/Anchorage', 'America/Anguilla', 'America/Antigua', 'America/Araguaina',
            'America/Argentina/Buenos_Aires', 'America/Argentina/Catamarca', 'America/Argentina/Cordoba', 'America/Argentina/Jujuy',
            'America/Argentina/La_Rioja', 'America/Argentina/Mendoza', 'America/Argentina/Rio_Gallegos', 'America/Argentina/Salta',
            'America/Argentina/San_Juan', 'America/Argentina/San_Luis', 'America/Argentina/Tucuman', 'America/Argentina/Ushuaia',
            'America/Aruba', 'America/Asuncion', 'America/Atikokan', 'America/Bahia', 'America/Bahia_Banderas', 'America/Barbados',
            'America/Belem', 'America/Belize', 'America/Blanc-Sablon', 'America/Boa_Vista', 'America/Bogota', 'America/Boise',
            'America/Buenos_Aires', 'America/Cambridge_Bay', 'America/Campo_Grande', 'America/Cancun', 'America/Caracas',
            'America/Cayenne', 'America/Cayman', 'America/Chicago', 'America/Chihuahua', 'America/Ciudad_Juarez', 'America/Costa_Rica',
            'America/Creston', 'America/Cuiaba', 'America/Curacao', 'America/Danmarkshavn', 'America/Dawson', 'America/Dawson_Creek',
            'America/Denver', 'America/Detroit', 'America/Dominica', 'America/Edmonton', 'America/Eirunepe', 'America/El_Salvador',
            'America/Fort_Nelson', 'America/Fortaleza', 'America/Glace_Bay', 'America/Goose_Bay', 'America/Grand_Turk',
            'America/Grenada', 'America/Guadeloupe', 'America/Guatemala', 'America/Guayaquil', 'America/Guyana', 'America/Halifax',
            'America/Havana', 'America/Hermosillo', 'America/Indiana/Indianapolis', 'America/Indiana/Knox', 'America/Indiana/Marengo',
            'America/Indiana/Petersburg', 'America/Indiana/Tell_City', 'America/Indiana/Vevay', 'America/Indiana/Vincennes', 'America/Indiana/Winamac',
            'America/Inuvik', 'America/Iqaluit', 'America/Jamaica', 'America/Jujuy', 'America/Juneau', 'America/Kentucky/Louisville',
            'America/Kentucky/Monticello', 'America/Kralendijk', 'America/La_Paz', 'America/Lima', 'America/Los_Angeles', 'America/Louisville',
            'America/Lower_Princes', 'America/Maceio', 'America/Managua', 'America/Manaus', 'America/Marigot', 'America/Martinique',
            'America/Matamoros', 'America/Mazatlan', 'America/Mendoza', 'America/Menominee', 'America/Merida', 'America/Metlakatla',
            'America/Mexico_City', 'America/Miquelon', 'America/Moncton', 'America/Monterrey', 'America/Montevideo', 'America/Montserrat',
            'America/Nassau', 'America/New_York', 'America/Nipigon', 'America/Nome', 'America/Noronha', 'America/North_Dakota/Beulah',
            'America/North_Dakota/Center', 'America/North_Dakota/New_Salem', 'America/Ojinaga', 'America/Panama', 'America/Pangnirtung',
            'America/Paramaribo', 'America/Phoenix', 'America/Port-au-Prince', 'America/Port_of_Spain', 'America/Porto_Velho',
            'America/Puerto_Rico', 'America/Punta_Arenas', 'America/Rainy_River', 'America/Rankin_Inlet', 'America/Recife',
            'America/Regina', 'America/Resolute', 'America/Rio_Branco', 'America/Santarem', 'America/Santiago', 'America/Santo_Domingo',
            'America/Sao_Paulo', 'America/Scoresbysund', 'America/Sitka', 'America/St_Barthelemy', 'America/St_Johns', 'America/St_Kitts',
            'America/St_Lucia', 'America/St_Thomas', 'America/St_Vincent', 'America/Swift_Current', 'America/Tegucigalpa', 'America/Thule',
            'America/Thunder_Bay', 'America/Tijuana', 'America/Toronto', 'America/Tortola', 'America/Vancouver', 'America/Whitehorse',
            'America/Winnipeg', 'America/Yakutat', 'America/Yellowknife',

            // Europe
            'Europe/Amsterdam', 'Europe/Andorra', 'Europe/Astrakhan', 'Europe/Athens', 'Europe/Belgrade', 'Europe/Berlin',
            'Europe/Bratislava', 'Europe/Brussels', 'Europe/Bucharest', 'Europe/Budapest', 'Europe/Busingen', 'Europe/Chisinau',
            'Europe/Copenhagen', 'Europe/Dublin', 'Europe/Gibraltar', 'Europe/Guernsey', 'Europe/Helsinki', 'Europe/Isle_of_Man',
            'Europe/Istanbul', 'Europe/Jersey', 'Europe/Kaliningrad', 'Europe/Kyiv', 'Europe/Kirov', 'Europe/Lisbon',
            'Europe/Ljubljana', 'Europe/London', 'Europe/Luxembourg', 'Europe/Madrid', 'Europe/Malta', 'Europe/Mariehamn',
            'Europe/Minsk', 'Europe/Monaco', 'Europe/Moscow', 'Europe/Oslo', 'Europe/Paris', 'Europe/Podgorica', 'Europe/Prague',
            'Europe/Riga', 'Europe/Rome', 'Europe/Samara', 'Europe/San_Marino', 'Europe/Sarajevo', 'Europe/Saratov', 'Europe/Simferopol',
            'Europe/Skopje', 'Europe/Sofia', 'Europe/Stockholm', 'Europe/Tallinn', 'Europe/Tirane', 'Europe/Ulyanovsk', 'Europe/Uzhgorod',
            'Europe/Vaduz', 'Europe/Vatican', 'Europe/Vienna', 'Europe/Vilnius', 'Europe/Volgograd', 'Europe/Warsaw', 'Europe/Zagreb',
            'Europe/Zaporozhye', 'Europe/Zurich',

            // Asia
            'Asia/Almaty', 'Asia/Amman', 'Asia/Anadyr', 'Asia/Aqtau', 'Asia/Aqtobe', 'Asia/Ashgabat', 'Asia/Atyrau', 'Asia/Baghdad',
            'Asia/Baku', 'Asia/Bangkok', 'Asia/Barnaul', 'Asia/Beirut', 'Asia/Bishkek', 'Asia/Brunei', 'Asia/Chita', 'Asia/Choibalsan',
            'Asia/Colombo', 'Asia/Damascus', 'Asia/Dhaka', 'Asia/Dili', 'Asia/Dubai', 'Asia/Dushanbe', 'Asia/Famagusta', 'Asia/Gaza',
            'Asia/Hebron', 'Asia/Ho_Chi_Minh', 'Asia/Hong_Kong', 'Asia/Hovd', 'Asia/Irkutsk', 'Asia/Jakarta', 'Asia/Jayapura',
            'Asia/Jerusalem', 'Asia/Kabul', 'Asia/Kamchatka', 'Asia/Karachi', 'Asia/Kathmandu', 'Asia/Khandyga', 'Asia/Kolkata',
            'Asia/Krasnoyarsk', 'Asia/Kuala_Lumpur', 'Asia/Kuching', 'Asia/Kuwait', 'Asia/Macau', 'Asia/Magadan', 'Asia/Makassar',
            'Asia/Manila', 'Asia/Muscat', 'Asia/Nicosia', 'Asia/Novokuznetsk', 'Asia/Novosibirsk', 'Asia/Omsk', 'Asia/Oral',
            'Asia/Phnom_Penh', 'Asia/Pontianak', 'Asia/Pyongyang', 'Asia/Qatar', 'Asia/Qostanay', 'Asia/Qyzylorda', 'Asia/Riyadh',
            'Asia/Sakhalin', 'Asia/Samarkand', 'Asia/Seoul', 'Asia/Shanghai', 'Asia/Singapore', 'Asia/Srednekolymsk', 'Asia/Taipei',
            'Asia/Tashkent', 'Asia/Tbilisi', 'Asia/Tehran', 'Asia/Thimphu', 'Asia/Tokyo', 'Asia/Tomsk', 'Asia/Ulaanbaatar',
            'Asia/Urumqi', 'Asia/Ust-Nera', 'Asia/Vientiane', 'Asia/Vladivostok', 'Asia/Yakutsk', 'Asia/Yangon', 'Asia/Yekaterinburg',
            'Asia/Yerevan',

            // Africa
            'Africa/Abidjan', 'Africa/Accra', 'Africa/Addis_Ababa', 'Africa/Algiers', 'Africa/Asmara', 'Africa/Bamako', 'Africa/Bangui',
            'Africa/Banjul', 'Africa/Bissau', 'Africa/Blantyre', 'Africa/Brazzaville', 'Africa/Bujumbura', 'Africa/Cairo', 'Africa/Casablanca',
            'Africa/Ceuta', 'Africa/Conakry', 'Africa/Dakar', 'Africa/Dar_es_Salaam', 'Africa/Djibouti', 'Africa/Douala', 'Africa/El_Aaiun',
            'Africa/Freetown', 'Africa/Gaborone', 'Africa/Harare', 'Africa/Johannesburg', 'Africa/Juba', 'Africa/Kampala', 'Africa/Khartoum',
            'Africa/Kigali', 'Africa/Kinshasa', 'Africa/Lagos', 'Africa/Libreville', 'Africa/Lome', 'Africa/Luanda', 'Africa/Lubumbashi',
            'Africa/Lusaka', 'Africa/Malabo', 'Africa/Maputo', 'Africa/Maseru', 'Africa/Mbabane', 'Africa/Mogadishu', 'Africa/Monrovia',
            'Africa/Nairobi', 'Africa/Ndjamena', 'Africa/Niamey', 'Africa/Nouakchott', 'Africa/Ouagadougou', 'Africa/Porto-Novo',
            'Africa/Sao_Tome', 'Africa/Tripoli', 'Africa/Tunis', 'Africa/Windhoek',

            // Pacific & Australia
            'Australia/Adelaide', 'Australia/Brisbane', 'Australia/Broken_Hill', 'Australia/Darwin', 'Australia/Eucla', 'Australia/Hobart',
            'Australia/Lindeman', 'Australia/Lord_Howe', 'Australia/Melbourne', 'Australia/Perth', 'Australia/Sydney',
            'Pacific/Apia', 'Pacific/Auckland', 'Pacific/Bougainville', 'Pacific/Chatham', 'Pacific/Chuuk', 'Pacific/Easter',
            'Pacific/Efate', 'Pacific/Fakaofo', 'Pacific/Fiji', 'Pacific/Funafuti', 'Pacific/Galapagos', 'Pacific/Gambier',
            'Pacific/Guadalcanal', 'Pacific/Guam', 'Pacific/Honolulu', 'Pacific/Kanton', 'Pacific/Kiritimati', 'Pacific/Kosrae',
            'Pacific/Kwajalein', 'Pacific/Majuro', 'Pacific/Marquesas', 'Pacific/Midway', 'Pacific/Nauru', 'Pacific/Niue',
            'Pacific/Norfolk', 'Pacific/Noumea', 'Pacific/Pago_Pago', 'Pacific/Palau', 'Pacific/Pitcairn', 'Pacific/Pohnpei',
            'Pacific/Port_Moresby', 'Pacific/Rarotonga', 'Pacific/Saipan', 'Pacific/Tahiti', 'Pacific/Tarawa', 'Pacific/Tongatapu',
            'Pacific/Wake', 'Pacific/Wallis',

            // Atlantic & Indian
            'Atlantic/Azores', 'Atlantic/Bermuda', 'Atlantic/Canary', 'Atlantic/Cape_Verde', 'Atlantic/Faroe', 'Atlantic/Madeira',
            'Atlantic/Reykjavik', 'Atlantic/South_Georgia', 'Atlantic/Stanley', 'Indian/Antananarivo', 'Indian/Chagos',
            'Indian/Christmas', 'Indian/Cocos', 'Indian/Comoro', 'Indian/Kerguelen', 'Indian/Mahe', 'Indian/Maldives',
            'Indian/Mauritius', 'Indian/Mayotte', 'Indian/Reunion',

            // UTC
            'UTC'
        ];

        var intlTzs = [];
        if (typeof Intl !== 'undefined' && Intl.supportedValuesOf) {
            try {
                intlTzs = Intl.supportedValuesOf('timeZone');
            } catch (e) {
                intlTzs = [];
            }
        }

        var allTzs = Array.from(new Set(comprehensiveTzs.concat(intlTzs))).sort();

        var popularTzs = [
            'America/Sao_Paulo', 'America/Fortaleza', 'America/Manaus',
            'America/New_York', 'America/Chicago', 'America/Los_Angeles',
            'UTC', 'Europe/London', 'Europe/Lisbon', 'Europe/Paris', 'Europe/Berlin',
            'Asia/Tokyo', 'Asia/Shanghai', 'Australia/Sydney'
        ];

        var groups = {
            'Popular': [],
            'Americas': [],
            'Europe': [],
            'Asia': [],
            'Pacific & Australia': [],
            'Africa': [],
            'Atlantic & Indian': [],
            'UTC & Other': []
        };

        popularTzs.forEach(function (tz) {
            if (allTzs.indexOf(tz) !== -1 || tz === 'UTC') {
                groups['Popular'].push(tz);
            }
        });

        allTzs.forEach(function (tz) {
            if (tz.startsWith('America/')) {
                groups['Americas'].push(tz);
            } else if (tz.startsWith('Europe/')) {
                groups['Europe'].push(tz);
            } else if (tz.startsWith('Asia/')) {
                groups['Asia'].push(tz);
            } else if (tz.startsWith('Australia/') || tz.startsWith('Pacific/')) {
                groups['Pacific & Australia'].push(tz);
            } else if (tz.startsWith('Africa/')) {
                groups['Africa'].push(tz);
            } else if (tz.startsWith('Atlantic/') || tz.startsWith('Indian/')) {
                groups['Atlantic & Indian'].push(tz);
            } else {
                groups['UTC & Other'].push(tz);
            }
        });

        var html = '';

        var isAutoSelected = !currentTz;
        html += '<div class="tz-group" data-group="auto">';
        html += '  <div class="tz-option' + (isAutoSelected ? ' selected' : '') + '" data-tz="" data-search="automatic system default auto ' + systemTz.toLowerCase() + '">';
        html += '    <div class="tz-option-main">';
        html += '      <span class="tz-option-name">Automatic (System Default)</span>';
        html += '      <span class="tz-option-sub">Uses host OS timezone (' + systemTz + ')</span>';
        html += '    </div>';
        html += '    <div class="tz-option-meta">';
        html += '      <span class="tz-badge badge-auto">Auto</span>';
        html += '      <svg class="tz-check-icon" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path></svg>';
        html += '    </div>';
        html += '  </div>';
        html += '</div>';

        function buildSearchKeywords(tz, city, offset, groupName) {
            var tokens = [
                tz.toLowerCase(),
                tz.replace(/_/g, ' ').toLowerCase(),
                tz.replace(/\//g, ' ').toLowerCase(),
                city.toLowerCase(),
                groupName.toLowerCase()
            ];

            if (offset) {
                var off = offset.toLowerCase();
                tokens.push(off);
                tokens.push(off.replace('utc', 'gmt'));
                tokens.push(off.replace('utc', ''));
                var numeric = off.replace('utc', '').replace(':00', '');
                tokens.push(numeric);
                if (numeric.startsWith('-0')) {
                    tokens.push('-' + numeric.substring(2));
                } else if (numeric.startsWith('+0')) {
                    tokens.push('+' + numeric.substring(2));
                }
            }

            // Country & regional aliases for quick search
            if (/Sao_Paulo|Fortaleza|Manaus|Recife|Bahia|Belem|Cuiaba|Campo_Grande|Porto_Velho|Boa_Vista|Rio_Branco|Maceio|Santarem|Noronha|Araguaina/.test(tz)) {
                tokens.push('brazil brasil brt');
            } else if (/Buenos_Aires|Cordoba|Mendoza|Catamarca|Jujuy|Salta|San_Juan|Tucuman|Ushuaia/.test(tz)) {
                tokens.push('argentina art');
            } else if (/Santiago|Punta_Arenas/.test(tz)) {
                tokens.push('chile clt');
            } else if (/Bogota/.test(tz)) {
                tokens.push('colombia');
            } else if (/Lima/.test(tz)) {
                tokens.push('peru');
            } else if (/Montevideo/.test(tz)) {
                tokens.push('uruguay');
            } else if (/Mexico_City|Cancun|Monterrey|Tijuana|Ciudad_Juarez|Chihuahua|Hermosillo|Mazatlan/.test(tz)) {
                tokens.push('mexico');
            } else if (/New_York|Chicago|Los_Angeles|Denver|Phoenix|Detroit|Indianapolis|Anchorage|Honolulu|Boise/.test(tz)) {
                tokens.push('usa united states america');
            } else if (/Toronto|Vancouver|Montreal|Edmonton|Winnipeg|Halifax|St_Johns|Calgary/.test(tz)) {
                tokens.push('canada');
            } else if (/London/.test(tz)) {
                tokens.push('uk united kingdom britain england gmt bst');
            } else if (/Lisbon|Madeira|Azores/.test(tz)) {
                tokens.push('portugal');
            } else if (/Madrid|Ceuta|Canary/.test(tz)) {
                tokens.push('spain espana');
            } else if (/Paris/.test(tz)) {
                tokens.push('france');
            } else if (/Berlin|Busingen/.test(tz)) {
                tokens.push('germany deutschland');
            } else if (/Rome/.test(tz)) {
                tokens.push('italy italia');
            } else if (/Tokyo/.test(tz)) {
                tokens.push('japan jst');
            } else if (/Seoul/.test(tz)) {
                tokens.push('korea');
            } else if (/Shanghai|Beijing|Hong_Kong|Macau|Urumqi/.test(tz)) {
                tokens.push('china');
            } else if (/Sydney|Melbourne|Brisbane|Perth|Adelaide|Darwin|Hobart/.test(tz)) {
                tokens.push('australia');
            } else if (/Auckland|Chatham/.test(tz)) {
                tokens.push('new zealand');
            }

            return tokens.join(' ');
        }

        Object.keys(groups).forEach(function (groupName) {
            var list = groups[groupName];
            if (!list || list.length === 0) return;

            html += '<div class="tz-group" data-group="' + groupName.toLowerCase() + '">';
            html += '  <div class="tz-group-title">' + groupName + ' (' + list.length + ')</div>';

            list.forEach(function (tz) {
                var offset = getTzOffset(tz);
                var city = getTzCity(tz);
                var isSelected = currentTz === tz;
                var searchStr = buildSearchKeywords(tz, city, offset, groupName);

                html += '  <div class="tz-option' + (isSelected ? ' selected' : '') + '" data-tz="' + tz + '" data-offset="' + offset + '" data-search="' + searchStr + '">';
                html += '    <div class="tz-option-main">';
                html += '      <span class="tz-option-name">' + tz + '</span>';
                html += '      <span class="tz-option-sub">' + city + '</span>';
                html += '    </div>';
                html += '    <div class="tz-option-meta">';
                if (offset) {
                    html += '      <span class="tz-badge badge-offset">' + offset + '</span>';
                }
                html += '      <svg class="tz-check-icon" fill="none" stroke="currentColor" viewBox="0 0 24 24"><path stroke-linecap="round" stroke-linejoin="round" stroke-width="2.5" d="M5 13l4 4L19 7"></path></svg>';
                html += '    </div>';
                html += '  </div>';
            });

            html += '</div>';
        });

        html += '<div class="tz-empty" id="tz-empty" style="display: none;">No timezones found matching your search.</div>';
        optionsList.innerHTML = html;

        function selectTimezone(tz, offset) {
            hiddenInput.value = tz;
            if (!tz) {
                triggerLabel.textContent = 'Automatic (System: ' + systemTz + ')';
                triggerBadge.textContent = 'Auto';
                triggerBadge.className = 'tz-badge badge-auto';
            } else {
                var displayOffset = offset || getTzOffset(tz);
                triggerLabel.textContent = tz + (displayOffset ? ' (' + displayOffset + ')' : '');
                triggerBadge.textContent = displayOffset || 'Custom';
                triggerBadge.className = 'tz-badge badge-offset';
            }

            optionsList.querySelectorAll('.tz-option').forEach(function (opt) {
                opt.classList.toggle('selected', opt.dataset.tz === tz);
                opt.classList.remove('highlighted');
            });

            closeDropdown();
        }

        function updatePlacement() {
            var rect = wrapper.getBoundingClientRect();
            var spaceBelow = window.innerHeight - rect.bottom;
            var spaceAbove = rect.top;
            var dropdownHeight = 390;

            if (spaceBelow < dropdownHeight && spaceAbove > 260) {
                wrapper.classList.add('dropup');
            } else {
                wrapper.classList.remove('dropup');
            }
        }

        function openDropdown() {
            wrapper.classList.add('open');
            trigger.setAttribute('aria-expanded', 'true');
            var section = wrapper.closest('.settings-section');
            if (section) {
                section.style.zIndex = '100';
            }
            updatePlacement();
            searchInput.value = '';
            searchClear.style.display = 'none';
            filterOptions('');
            setTimeout(function () {
                searchInput.focus();
                try {
                    dropdown.scrollIntoView({ behavior: 'smooth', block: 'nearest' });
                } catch (e) {}
            }, 60);
        }

        function closeDropdown() {
            wrapper.classList.remove('open');
            wrapper.classList.remove('dropup');
            trigger.setAttribute('aria-expanded', 'false');
            var section = wrapper.closest('.settings-section');
            if (section) {
                section.style.zIndex = '';
            }
        }

        window.addEventListener('resize', function () {
            if (wrapper.classList.contains('open')) {
                updatePlacement();
            }
        });

        trigger.addEventListener('click', function (e) {
            e.preventDefault();
            e.stopPropagation();
            if (wrapper.classList.contains('open')) {
                closeDropdown();
            } else {
                openDropdown();
            }
        });

        function getVisibleOptions() {
            return Array.from(optionsList.querySelectorAll('.tz-option')).filter(function (opt) {
                return opt.style.display !== 'none' && opt.closest('.tz-group').style.display !== 'none';
            });
        }

        function filterOptions(query) {
            var clean = (query || '').trim().toLowerCase();
            var visibleCount = 0;
            var groupsEl = optionsList.querySelectorAll('.tz-group');

            groupsEl.forEach(function (groupEl) {
                var options = groupEl.querySelectorAll('.tz-option');
                var groupVisible = 0;

                options.forEach(function (opt) {
                    opt.classList.remove('highlighted');
                    var searchData = opt.dataset.search || '';
                    var matches = !clean || searchData.indexOf(clean) !== -1;
                    opt.style.display = matches ? 'flex' : 'none';
                    if (matches) {
                        groupVisible++;
                        visibleCount++;
                    }
                });

                groupEl.style.display = groupVisible > 0 ? 'block' : 'none';
            });

            var emptyEl = document.getElementById('tz-empty');
            if (emptyEl) {
                emptyEl.style.display = visibleCount === 0 ? 'block' : 'none';
            }
        }

        searchInput.addEventListener('input', function () {
            var q = searchInput.value;
            searchClear.style.display = q ? 'block' : 'none';
            filterOptions(q);
        });

        searchClear.addEventListener('click', function (e) {
            e.stopPropagation();
            searchInput.value = '';
            searchClear.style.display = 'none';
            filterOptions('');
            searchInput.focus();
        });

        optionsList.addEventListener('click', function (e) {
            var opt = e.target.closest('.tz-option');
            if (!opt) return;
            var tz = opt.dataset.tz || '';
            var offset = opt.dataset.offset || '';
            selectTimezone(tz, offset);
        });

        searchInput.addEventListener('keydown', function (e) {
            if (e.key === 'Escape') {
                closeDropdown();
                trigger.focus();
            } else if (e.key === 'ArrowDown') {
                e.preventDefault();
                var visible = getVisibleOptions();
                if (visible.length === 0) return;
                var currentIdx = visible.findIndex(function (el) { return el.classList.contains('highlighted'); });
                var nextIdx = currentIdx < visible.length - 1 ? currentIdx + 1 : 0;
                visible.forEach(function (el) { el.classList.remove('highlighted'); });
                visible[nextIdx].classList.add('highlighted');
                visible[nextIdx].scrollIntoView({ block: 'nearest' });
            } else if (e.key === 'ArrowUp') {
                e.preventDefault();
                var visible = getVisibleOptions();
                if (visible.length === 0) return;
                var currentIdx = visible.findIndex(function (el) { return el.classList.contains('highlighted'); });
                var prevIdx = currentIdx > 0 ? currentIdx - 1 : visible.length - 1;
                visible.forEach(function (el) { el.classList.remove('highlighted'); });
                visible[prevIdx].classList.add('highlighted');
                visible[prevIdx].scrollIntoView({ block: 'nearest' });
            } else if (e.key === 'Enter') {
                e.preventDefault();
                var highlighted = optionsList.querySelector('.tz-option.highlighted');
                if (!highlighted) {
                    var visible = getVisibleOptions();
                    if (visible.length > 0) highlighted = visible[0];
                }
                if (highlighted) {
                    selectTimezone(highlighted.dataset.tz || '', highlighted.dataset.offset || '');
                }
            }
        });

        document.addEventListener('click', function (e) {
            if (!wrapper.contains(e.target)) {
                closeDropdown();
            }
        });

        if (currentTz) {
            var curOffset = getTzOffset(currentTz);
            if (curOffset) {
                triggerLabel.textContent = currentTz + ' (' + curOffset + ')';
                triggerBadge.textContent = curOffset;
            }
        }
    }

    // Horizontally scrolling tab strips (settings nav on narrow screens) must
    // reveal the active tab instead of leaving it off-screen.
    function revealActiveTabs() {
        document.querySelectorAll('.settings-nav').forEach(function (nav) {
            if (nav.scrollWidth <= nav.clientWidth) return;
            var active = nav.querySelector('.nav-item.active');
            if (!active) return;
            var navRect = nav.getBoundingClientRect();
            var tabRect = active.getBoundingClientRect();
            nav.scrollLeft += (tabRect.left - navRect.left) - (navRect.width - tabRect.width) / 2;
        });
    }

    // Escape closes the topmost HTMX-loaded modal (#modal-container). A nested
    // confirm dialog (batch confirm) is closed first, and the command palette
    // handles its own Escape.
    function initModalEscape() {
        document.addEventListener('keydown', function (e) {
            if (e.key !== 'Escape' || e.defaultPrevented) return;
            var palette = document.querySelector('.cmdk-backdrop.open');
            if (palette) return;
            var confirmDialog = document.getElementById('batch-confirm-overlay');
            if (confirmDialog) {
                confirmDialog.remove();
                return;
            }
            var modal = document.getElementById('modal-container');
            if (modal) {
                e.preventDefault();
                modal.remove();
            }
        });
    }

    // Long synopses collapse on phones (CSS clamps .is-clamped below 768px);
    // a "Show more" toggle appears only when the clamped text actually overflows.
    var mobileQuery = window.matchMedia ? window.matchMedia('(max-width: 768px)') : null;

    function updateSynopsisClamp() {
        document.querySelectorAll('.show-synopsis').forEach(function (p) {
            var btn = p.nextElementSibling;
            if (!btn || !btn.classList.contains('synopsis-toggle')) {
                btn = document.createElement('button');
                btn.type = 'button';
                btn.className = 'synopsis-toggle';
                btn.addEventListener('click', function () {
                    var expanded = p.classList.toggle('is-expanded');
                    btn.textContent = expanded ? 'Show less' : 'Show more';
                    btn.setAttribute('aria-expanded', expanded ? 'true' : 'false');
                });
                p.insertAdjacentElement('afterend', btn);
            }
            var expanded = p.classList.contains('is-expanded');
            p.classList.add('is-clamped');
            p.classList.remove('is-expanded');
            var overflows = p.scrollHeight > p.clientHeight + 2;
            if (expanded) p.classList.add('is-expanded');
            if (!overflows && !expanded) p.classList.remove('is-clamped');
            btn.hidden = !overflows && !expanded;
            btn.textContent = expanded ? 'Show less' : 'Show more';
            btn.setAttribute('aria-expanded', expanded ? 'true' : 'false');
        });
    }

    function initResponsiveHelpers() {
        updateSynopsisClamp();
        revealActiveTabs();
        if (mobileQuery) {
            var onChange = function () {
                updateSynopsisClamp();
                revealActiveTabs();
            };
            if (mobileQuery.addEventListener) mobileQuery.addEventListener('change', onChange);
            else if (mobileQuery.addListener) mobileQuery.addListener(onChange);
        }
    }

    function init() {
        connect();
        initModalEscape();
        initSidebar();
        initTimezoneSelect();
        initResponsiveHelpers();
    }

    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', init);
    } else {
        init();
    }

    function copyTorrentHash(hash) {
        if (!hash) return;
        var onSuccess = function () {
            displayToast('Hash copied: ' + hash.slice(0, 8), 'info');
        };
        if (navigator.clipboard && navigator.clipboard.writeText) {
            navigator.clipboard.writeText(hash).then(onSuccess).catch(function () {
                fallbackCopyText(hash, onSuccess);
            });
            return;
        }
        fallbackCopyText(hash, onSuccess);
    }

    function fallbackCopyText(text, onSuccess) {
        var el = document.createElement('textarea');
        el.value = text;
        el.setAttribute('readonly', '');
        el.style.position = 'fixed';
        el.style.opacity = '0';
        document.body.appendChild(el);
        el.select();
        try {
            if (document.execCommand('copy') && onSuccess) {
                onSuccess();
            }
        } catch (e) {
            // ignore clipboard errors
        }
        document.body.removeChild(el);
    }

    window.showToast = showToast;
    window.toast = displayToast;
    window.copyTorrentHash = copyTorrentHash;
    window.handleAliasAdded = handleAliasAdded;
    window.addShowSearchPatternRow = addShowSearchPatternRow;
    window.addShowSeasonMappingRow = addShowSeasonMappingRow;
    window.removeShowSeasonMappingRow = removeShowSeasonMappingRow;
    window.updateSeasonMappingPreview = updateSeasonMappingPreview;
    window.refreshSeasonMappingPreviews = refreshSeasonMappingPreviews;
})();

/* ==========================================================================
   Gorgon UX: Ctrl+K Command Palette & Poster-Tinted Show Hero
   ========================================================================== */
(function () {
    'use strict';

    var NAV_ITEMS = [
        { label: 'Today', meta: 'Overview', href: '/today' },
        { label: 'TV Series', meta: 'Library', href: '/shows' },
        { label: 'Calendar', meta: 'Schedule', href: '/calendar' },
        { label: 'Downloads', meta: 'Queue', href: '/downloads' },
        { label: 'History', meta: 'Activity', href: '/history' },
        { label: 'Add Show', meta: 'Search TVMaze', href: '/add-show' },
        { label: 'Health', meta: 'System', href: '/system' },
        { label: 'Logs', meta: 'System', href: '/logs' },
        { label: 'Settings', meta: 'Config', href: '/settings' }
    ];

    var backdrop = document.getElementById('cmdk-backdrop');
    var input = document.getElementById('cmdk-input');
    var listEl = document.getElementById('cmdk-list');
    var activeIdx = 0;
    var currentEntries = [];
    var fetchTimer = null;

    function openPalette() {
        if (!backdrop || !input) return;
        backdrop.classList.add('open');
        input.value = '';
        activeIdx = 0;
        renderResults('', []);
        fetchShows('');
        setTimeout(function () { input.focus(); }, 10);
    }

    function closePalette() {
        if (!backdrop) return;
        backdrop.classList.remove('open');
    }

    window.openGorgonCommandPalette = openPalette;

    function fetchShows(query) {
        fetch('/front/command-palette/search?q=' + encodeURIComponent(query))
            .then(function (r) { return r.ok ? r.json() : { shows: [] }; })
            .then(function (data) {
                renderResults(query, (data && data.shows) || []);
            })
            .catch(function () {});
    }

    function escapeHtml(str) {
        return String(str || '').replace(/[&<>"']/g, function (c) {
            return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c];
        });
    }

    function renderResults(query, shows) {
        if (!listEl) return;
        var q = (query || '').trim().toLowerCase();
        var entries = [];
        var html = '';

        if (shows.length > 0) {
            html += '<div class="cmdk-group-label">Series</div>';
            shows.forEach(function (s) {
                var idx = entries.length;
                entries.push({ type: 'link', href: '/show/' + s.id });
                html += '<button type="button" class="cmdk-item" data-cmdk-idx="' + idx + '">' +
                    '<span>' + escapeHtml(s.name) + '</span>' +
                    '<span class="cmdk-item-meta">Open · ' + escapeHtml(s.status || '') + '</span>' +
                    '</button>';

                if (q.length >= 2) {
                    var actIdx = entries.length;
                    entries.push({ type: 'search-wanted', showId: s.id, showName: s.name });
                    html += '<button type="button" class="cmdk-item" data-cmdk-idx="' + actIdx + '">' +
                        '<span>Search wanted in ' + escapeHtml(s.name) + '</span>' +
                        '<span class="cmdk-item-meta">Action</span>' +
                        '</button>';
                }
            });
        }

        var matchedNav = NAV_ITEMS.filter(function (item) {
            return !q || item.label.toLowerCase().indexOf(q) !== -1 || item.meta.toLowerCase().indexOf(q) !== -1;
        });
        if (matchedNav.length > 0) {
            html += '<div class="cmdk-group-label">Navigation</div>';
            matchedNav.forEach(function (item) {
                var idx = entries.length;
                entries.push({ type: 'link', href: item.href });
                html += '<button type="button" class="cmdk-item" data-cmdk-idx="' + idx + '">' +
                    '<span>' + escapeHtml(item.label) + '</span>' +
                    '<span class="cmdk-item-meta">' + escapeHtml(item.meta) + '</span>' +
                    '</button>';
            });
        }

        if (q.length >= 2) {
            var addIdx = entries.length;
            entries.push({ type: 'link', href: '/add-show?q=' + encodeURIComponent(query.trim()) });
            html += '<div class="cmdk-group-label">Discover</div>';
            html += '<button type="button" class="cmdk-item" data-cmdk-idx="' + addIdx + '">' +
                '<span>Find "' + escapeHtml(query.trim()) + '" on TVMaze...</span>' +
                '<span class="cmdk-item-meta">Add Show</span>' +
                '</button>';
        }

        currentEntries = entries;
        if (activeIdx >= entries.length) activeIdx = 0;
        listEl.innerHTML = html || '<div class="cmdk-group-label">No Matches</div>';
        updateActiveHighlight();

        listEl.querySelectorAll('.cmdk-item').forEach(function (btn) {
            btn.addEventListener('click', function () {
                executeEntry(parseInt(btn.getAttribute('data-cmdk-idx'), 10));
            });
        });
    }

    function updateActiveHighlight() {
        if (!listEl) return;
        listEl.querySelectorAll('.cmdk-item').forEach(function (btn, i) {
            btn.classList.toggle('active', i === activeIdx);
            if (i === activeIdx) btn.scrollIntoView({ block: 'nearest' });
        });
    }

    function executeEntry(idx) {
        var entry = currentEntries[idx];
        if (!entry) return;
        closePalette();
        if (entry.type === 'link') {
            window.location.href = entry.href;
        } else if (entry.type === 'search-wanted') {
            fetch('/api/v1/database/show/episode/search/all', {
                method: 'POST',
                headers: { 'Content-Type': 'application/json' },
                body: JSON.stringify({ id: entry.showId })
            });
        }
    }

    document.addEventListener('keydown', function (e) {
        if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
            e.preventDefault();
            if (backdrop && backdrop.classList.contains('open')) {
                closePalette();
            } else {
                openPalette();
            }
            return;
        }
        if (!backdrop || !backdrop.classList.contains('open')) return;
        if (e.key === 'Escape') {
            e.preventDefault();
            closePalette();
        } else if (e.key === 'ArrowDown') {
            e.preventDefault();
            if (currentEntries.length > 0) {
                activeIdx = (activeIdx + 1) % currentEntries.length;
                updateActiveHighlight();
            }
        } else if (e.key === 'ArrowUp') {
            e.preventDefault();
            if (currentEntries.length > 0) {
                activeIdx = (activeIdx - 1 + currentEntries.length) % currentEntries.length;
                updateActiveHighlight();
            }
        } else if (e.key === 'Enter') {
            e.preventDefault();
            executeEntry(activeIdx);
        }
    });

    if (backdrop) {
        backdrop.addEventListener('click', function (e) {
            if (e.target === backdrop) closePalette();
        });
    }

    if (input) {
        input.addEventListener('input', function () {
            var q = input.value;
            activeIdx = 0;
            clearTimeout(fetchTimer);
            fetchTimer = setTimeout(function () { fetchShows(q); }, 120);
        });
    }

    // Poster-tinted Show Hero: sample dominant hue softly when poster loads
    function applyPosterHeroTint() {
        var hero = document.querySelector('.show-hero');
        var img = document.querySelector('.hero-poster img');
        if (!hero || !img) return;

        function sample() {
            try {
                var canvas = document.createElement('canvas');
                canvas.width = 16;
                canvas.height = 24;
                var ctx = canvas.getContext('2d');
                if (!ctx) return;
                ctx.drawImage(img, 0, 0, 16, 24);
                var data = ctx.getImageData(0, 0, 16, 24).data;
                var r = 0, g = 0, b = 0, count = 0;
                for (var i = 0; i < data.length; i += 4) {
                    var pr = data[i], pg = data[i + 1], pb = data[i + 2];
                    var lum = (pr + pg + pb) / 3;
                    if (lum > 35 && lum < 220) {
                        r += pr; g += pg; b += pb; count++;
                    }
                }
                if (count > 0) {
                    hero.style.setProperty('--hero-tint', 'rgba(' +
                        Math.round(r / count) + ',' +
                        Math.round(g / count) + ',' +
                        Math.round(b / count) + ',0.16)');
                }
            } catch (_) {
                // Cross-origin poster: keep subtle gold fallback
            }
        }

        if (img.complete && img.naturalWidth > 0) {
            sample();
        } else {
            img.addEventListener('load', sample, { once: true });
        }
    }

    if (document.readyState === 'loading') {
        document.addEventListener('DOMContentLoaded', applyPosterHeroTint);
    } else {
        applyPosterHeroTint();
    }
})();

/* ==========================================================================
   Calendar: keep today's "now" line and aired state current while the tab is open
   ========================================================================== */
(function () {
    'use strict';

    function refreshTodayColumn() {
        var col = document.querySelector('#calendar-page .cal-day-col-today');
        if (!col) return;

        var links = Array.prototype.slice.call(col.querySelectorAll('.cal-card-link[data-airstamp]'));
        var now = Date.now() / 1000;
        var aired = 0;

        links.forEach(function (link) {
            var stamp = parseInt(link.getAttribute('data-airstamp'), 10) || 0;
            var isAired = stamp > 0 && stamp <= now;
            var card = link.querySelector('.cal-card');
            if (card) card.classList.toggle('is-aired', isAired);
            if (isAired) aired++;
        });

        var line = col.querySelector('.cal-now-line');
        // Only meaningful when it splits the day: aired episodes above, upcoming below.
        if (aired === 0 || aired === links.length) {
            if (line) line.remove();
            return;
        }
        if (!line) {
            line = document.createElement('div');
            line.className = 'cal-now-line';
            line.setAttribute('aria-label', 'Now');
            line.innerHTML = '<span>Now</span>';
        }
        var firstUpcoming = links[aired];
        if (line.nextElementSibling !== firstUpcoming) {
            firstUpcoming.parentNode.insertBefore(line, firstUpcoming);
        }
    }

    setInterval(refreshTodayColumn, 60000);
    document.addEventListener('visibilitychange', function () {
        if (!document.hidden) refreshTodayColumn();
    });
    document.body.addEventListener('htmx:afterSwap', refreshTodayColumn);
})();
