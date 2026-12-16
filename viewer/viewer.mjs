import * as pdf from './pdf.min.mjs';

globalThis.pdfjsLib = pdf;
pdf.GlobalWorkerOptions.workerSrc = new URL('./pdf.worker.min.mjs', import.meta.url).href;
const { EventBus, PDFLinkService, PDFViewer, ScrollMode } = await import('./pdf_viewer.mjs');
const el = id => document.getElementById(id);
const container = el('viewerContainer');
const controls = el('viewerTools');
const status = el('viewerStatus');
const events = new EventBus();
const links = new PDFLinkService({ eventBus: events, externalLinkEnabled: false });
const viewer = new PDFViewer({
    container, eventBus: events, linkService: links,
    annotationMode: pdf.AnnotationMode.DISABLE, enableAutoLinking: false,
    maxCanvasPixels: 12 * 1024 * 1024,
});
links.setViewer(viewer);
const params = new URLSearchParams(location.search);
const positionKey = params.get('position');
let doc, loadingTask, storageKey, writeTimer, lastLocation, thumbnailObserver;
let initialized = false;
let drag;
controls.inert = true;

function readSource() {
    const source = new URL(params.get('file') || '', location.origin);
    if (source.origin !== location.origin) throw new Error('Document must come from this Grader session.');
    if (source.protocol === 'blob:') return source.href;
    if (/^\/api\/v1\/assignments\/[^/]+\/pdf\/[^/]+$/.test(source.pathname)) return source.href;
    throw new Error('No PDF was selected.');
}

function storedPosition() {
    if (!storageKey) return {};
    try { return JSON.parse(localStorage.getItem(storageKey)) || {}; }
    catch { return {}; }
}

function savePosition() {
    if (!storageKey || !initialized) return;
    try {
        localStorage.setItem(storageKey, JSON.stringify({
            page: viewer.currentPageNumber,
            rotation: viewer.pagesRotation,
            scale: viewer.currentScaleValue,
            continuous: viewer.scrollMode === ScrollMode.VERTICAL,
            left: lastLocation?.left,
            top: lastLocation?.top,
        }));
    } catch {}
}

function updateControls() {
    el('page').value = viewer.currentPageNumber;
    el('previous').disabled = viewer.currentPageNumber <= 1;
    el('next').disabled = viewer.currentPageNumber >= viewer.pagesCount;
    const mode = viewer.currentScaleValue;
    el('scale').value = ['page-width', 'page-fit', '1'].includes(mode) ? mode : 'custom';
    el('layout').value = viewer.scrollMode === ScrollMode.VERTICAL ? 'continuous' : 'single';
    const old = el('thumbnails').querySelector('[aria-current]');
    old?.removeAttribute('aria-current');
    el('thumbnails').querySelector('[data-page="' + viewer.currentPageNumber + '"]')?.setAttribute('aria-current','page');
}

function goTo(number) {
    if (!doc || !Number.isInteger(number)) return;
    viewer.currentPageNumber = Math.max(1, Math.min(doc.numPages, number));
    updateControls();
}

function deferSave() {
    if (!initialized) return;
    clearTimeout(writeTimer);
    writeTimer = setTimeout(savePosition, 250);
}

function showError(message) {
    status.textContent = message;
    controls.inert = true;
    if (el('openOriginal').href) {
        controls.inert = false;
        for (const field of controls.querySelectorAll('button,input,select')) field.disabled = true;
    }
}

function buildThumbnails() {
    const area = el('thumbnails');
    if (thumbnailObserver) return;
    const tasks = new Map();
    thumbnailObserver = new IntersectionObserver(entries => {
        for (const entry of entries) {
            const button = entry.target;
            if (!entry.isIntersecting) {
                tasks.get(button)?.cancel?.();
                tasks.delete(button);
                button.querySelector('canvas')?.remove();
                continue;
            }
            if (tasks.has(button) || button.querySelector('canvas')) continue;
            const pending = {};
            tasks.set(button, pending);
            doc.getPage(Number(button.dataset.page)).then(page => {
                if (tasks.get(button) !== pending) return;
                const original = page.getViewport({ scale: 1 });
                const viewport = page.getViewport({ scale: Math.min(1, 84 / original.width) });
                const canvas = document.createElement('canvas');
                canvas.width = Math.ceil(viewport.width);
                canvas.height = Math.ceil(viewport.height);
                const task = page.render({ canvas, viewport, annotationMode: pdf.AnnotationMode.DISABLE });
                pending.cancel = () => task.cancel();
                return task.promise.then(() => {
                    if (tasks.get(button) === pending) button.prepend(canvas);
                });
            }).catch(() => {}).finally(() => {
                if (tasks.get(button) === pending) tasks.delete(button);
            });
        }
    }, { root: area, rootMargin: '90px' });
    for (let page = 1; page <= doc.numPages; page++) {
        const button = document.createElement('button');
        button.type = 'button';
        button.className = 'thumbnail';
        button.dataset.page = page;
        button.textContent = 'Page ' + page;
        button.onclick = () => goTo(page);
        area.append(button);
        thumbnailObserver.observe(button);
    }
    updateControls();
}

function bindControls() {
    el('page').onchange = () => goTo(Number(el('page').value));
    el('previous').onclick = () => goTo(viewer.currentPageNumber - 1);
    el('next').onclick = () => goTo(viewer.currentPageNumber + 1);
    el('scale').onchange = () => { viewer.currentScaleValue = el('scale').value; };
    el('zoomIn').onclick = () => viewer.increaseScale();
    el('zoomOut').onclick = () => viewer.decreaseScale();
    el('rotate').onclick = () => { viewer.pagesRotation = (viewer.pagesRotation + 90) % 360; };
    el('layout').onchange = () => { viewer.scrollMode = el('layout').value === 'continuous' ? ScrollMode.VERTICAL : ScrollMode.PAGE; };
    el('thumbToggle').onclick = () => {
        const area = el('thumbnails');
        area.hidden = !area.hidden;
        el('thumbToggle').setAttribute('aria-expanded', String(!area.hidden));
        if (!area.hidden) buildThumbnails();
    };
    el('pan').onclick = event => {
        const active = event.currentTarget.getAttribute('aria-pressed') !== 'true';
        event.currentTarget.setAttribute('aria-pressed', String(active));
        container.classList.toggle('pan', active);
    };
    container.onpointerdown = event => {
        if (event.pointerType === 'touch' || (event.button !== 1 && (event.button !== 0 || !container.classList.contains('pan')))) return;
        event.preventDefault();
        drag = { id: event.pointerId, x: event.clientX, y: event.clientY, left: container.scrollLeft, top: container.scrollTop };
        container.setPointerCapture(event.pointerId);
        container.classList.add('dragging');
    };
    container.onpointermove = event => {
        if (drag?.id !== event.pointerId) return;
        container.scrollLeft = drag.left - (event.clientX - drag.x);
        container.scrollTop = drag.top - (event.clientY - drag.y);
    };
    container.onlostpointercapture = () => { drag = null; container.classList.remove('dragging'); };
    container.onkeydown = event => {
        if (event.key === 'PageDown' || event.key === 'PageUp') {
            event.preventDefault();
            goTo(viewer.currentPageNumber + (event.key === 'PageDown' ? 1 : -1));
        }
    };
}

events.on('pagesinit', () => {
    const saved = storedPosition();
    viewer.scrollMode = saved.continuous ? ScrollMode.VERTICAL : ScrollMode.PAGE;
    if ([0, 90, 180, 270].includes(saved.rotation)) viewer.pagesRotation = saved.rotation;
    const scale = ['page-width', 'page-fit'].includes(saved.scale) ||
        (Number(saved.scale) >= 0.1 && Number(saved.scale) <= 10);
    viewer.currentScaleValue = scale ? saved.scale : 'page-width';
    if (Number.isInteger(saved.page) && saved.page >= 1 && saved.page <= doc.numPages) {
        if (Number.isFinite(saved.left) && Number.isFinite(saved.top)) {
            viewer.scrollPageIntoView({ pageNumber: saved.page, destArray: [null, { name: 'XYZ' }, saved.left, saved.top, null] });
        } else goTo(saved.page);
    }
    initialized = true;
    controls.inert = false;
    status.textContent = '';
    updateControls();
});
events.on('updateviewarea', ({ location: area }) => { lastLocation = area; deferSave(); });
for (const name of ['pagechanging','scalechanging','rotationchanging','scrollmodechanged']) {
    events.on(name, () => { updateControls(); deferSave(); });
}
events.on('pagerendered', ({ error }) => { if (error) status.textContent = 'This PDF page could not be rendered.'; });
window.addEventListener('pagehide', () => {
    savePosition();
    thumbnailObserver?.disconnect();
    loadingTask?.destroy().catch(() => {});
});
bindControls();

try {
    const file = readSource();
    el('openOriginal').href = file;
    loadingTask = pdf.getDocument({
        url: file,
        cMapUrl: new URL('./cmaps/', import.meta.url).href, cMapPacked: true,
        standardFontDataUrl: new URL('./standard_fonts/', import.meta.url).href,
        iccUrl: new URL('./iccs/', import.meta.url).href,
        wasmUrl: new URL('./wasm/', import.meta.url).href,
        isEvalSupported: false, maxImageSize: 64 * 1024 * 1024,
        canvasMaxAreaInBytes: 64 * 1024 * 1024,
    });
    doc = await loadingTask.promise;
    if (doc.numPages > 2500) throw new Error('This PDF exceeds the 2,500-page viewer limit. Open the original instead.');
    if (positionKey?.length <= 512) storageKey = 'grader.pdf.' + positionKey + '.' + doc.fingerprints.join('.');
    el('page').max = doc.numPages;
    el('pageCount').textContent = '/ ' + doc.numPages;
    links.setDocument(doc);
    viewer.setDocument(doc);
} catch (error) {
    showError(error.name === 'PasswordException' ? 'This PDF requires a password. Open the original to unlock it.' : 'Could not open this PDF in Grader. Use Open original to inspect the file.');
}
