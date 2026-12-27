// @summary 1:1 复刻国服 pointer-event 丝滑拖拽排序引擎（配合 TransitionGroup rl-move 让位动画）
import { onMounted, onUnmounted, ref, type Ref } from "vue";
import type { AccountSection } from "./useAccountList";

export function usePointerDrag(
  listScroll: Ref<HTMLElement | null>,
  allAccountIds: () => string[],
  onCommit: (nextIds: string[]) => void
) {
  const draggingId = ref("");
  const dragSec = ref("");
  const dragIds = ref<string[]>([]);

  let session: {
    id: string;
    key: string;
    pointer: number;
    startY: number;
    y: number;
    x: number;
    ids: string[];
    active: boolean;
  } | null = null;
  let scrollFrame = 0;
  let savedCursor = "";
  let savedSelect = "";
  let suppressClick = false;
  let suppressTimer: ReturnType<typeof setTimeout> | undefined;

  function sectionEl(key: string) {
    return Array.from(listScroll.value?.querySelectorAll<HTMLElement>(".sect") ?? []).find(
      (s) => s.dataset.sec === key
    );
  }

  function updateDragPosition() {
    if (!session?.active) return;
    const rows = Array.from(sectionEl(session.key)?.querySelectorAll<HTMLElement>(".lrow") ?? []);
    let at = rows.length;
    for (let i = 0; i < rows.length; i++) {
      const r = rows[i].getBoundingClientRect();
      if (session.y < r.top + r.height / 2) {
        at = i;
        break;
      }
    }
    const from = dragIds.value.indexOf(session.id);
    const next = dragIds.value.filter((id) => id !== session!.id);
    if (from < at) at--;
    next.splice(Math.max(0, Math.min(next.length, at)), 0, session.id);
    if (JSON.stringify(next) !== JSON.stringify(dragIds.value)) {
      dragIds.value = next;
    }
  }

  function scrollDrag() {
    const box = listScroll.value;
    if (!session?.active || !box) return;
    const r = box.getBoundingClientRect();
    if (session.x >= r.left && session.x <= r.right) {
      if (session.y < r.top + 30) box.scrollTop -= 8;
      else if (session.y > r.bottom - 30) box.scrollTop += 8;
    }
    updateDragPosition();
    scrollFrame = requestAnimationFrame(scrollDrag);
  }

  function clean() {
    cancelAnimationFrame(scrollFrame);
    window.removeEventListener("pointermove", onMove);
    window.removeEventListener("pointerup", onUp);
    window.removeEventListener("pointercancel", cancel);
    window.removeEventListener("blur", cancel);
    if (session) {
      document.body.style.cursor = savedCursor;
      document.body.style.userSelect = savedSelect;
    }
    session = null;
    draggingId.value = "";
    dragSec.value = "";
    dragIds.value = [];
  }

  function blockClick() {
    suppressClick = true;
    clearTimeout(suppressTimer);
    suppressTimer = setTimeout(() => {
      suppressClick = false;
    }, 180);
  }

  function cancel() {
    if (session?.active) blockClick();
    clean();
  }

  function onMove(e: PointerEvent) {
    if (!session || e.pointerId !== session.pointer) return;
    session.y = e.clientY;
    session.x = e.clientX;
    if (!session.active && Math.abs(e.clientY - session.startY) < 5) return;
    e.preventDefault();
    if (!session.active) {
      session.active = true;
      draggingId.value = session.id;
      dragSec.value = session.key;
      document.body.style.cursor = "grabbing";
      document.body.style.userSelect = "none";
      scrollFrame = requestAnimationFrame(scrollDrag);
    }
    updateDragPosition();
  }

  function onUp(e: PointerEvent) {
    if (!session || e.pointerId !== session.pointer) return;
    const d = session;
    const box = listScroll.value?.getBoundingClientRect();
    const secBox = sectionEl(d.key)?.getBoundingClientRect();
    const valid =
      d.active &&
      box &&
      secBox &&
      e.clientX >= box.left &&
      e.clientX <= box.right &&
      e.clientY >= Math.max(box.top, secBox.top) &&
      e.clientY <= Math.min(box.bottom, secBox.bottom);
    const tmp = [...dragIds.value];
    if (d.active) blockClick();
    clean();
    if (!valid || JSON.stringify(tmp) === JSON.stringify(d.ids)) return;
    onCommit(mergeSubsequence(allAccountIds(), tmp));
  }

  function onRowPointerDown(e: PointerEvent, sec: AccountSection, id: string) {
    if (e.button !== 0 || e.ctrlKey || e.metaKey || e.shiftKey || !sec.draggable || sec.rows.length <= 1) return;
    cancel();
    e.preventDefault();
    e.stopPropagation();
    savedCursor = document.body.style.cursor;
    savedSelect = document.body.style.userSelect;
    session = {
      id,
      key: sec.key,
      pointer: e.pointerId,
      startY: e.clientY,
      y: e.clientY,
      x: e.clientX,
      ids: sec.rows.map((r) => r.id),
      active: false
    };
    dragIds.value = [...session.ids];
    window.addEventListener("pointermove", onMove, { passive: false });
    window.addEventListener("pointerup", onUp);
    window.addEventListener("pointercancel", cancel);
    window.addEventListener("blur", cancel);
  }

  function rowsOf(sec: AccountSection) {
    if (dragSec.value !== sec.key || !session?.active) return sec.rows;
    const map = new Map(sec.rows.map((a) => [a.id, a]));
    return dragIds.value.map((id) => map.get(id)).filter((a): a is NonNullable<typeof a> => Boolean(a));
  }

  function isSuppressedClick() {
    return suppressClick || Boolean(session?.active);
  }

  function onEsc(e: KeyboardEvent) {
    if (e.key === "Escape") cancel();
  }

  onMounted(() => window.addEventListener("keydown", onEsc));
  onUnmounted(() => {
    cancel();
    clearTimeout(suppressTimer);
    window.removeEventListener("keydown", onEsc);
  });

  return { draggingId, dragSec, onRowPointerDown, rowsOf, cancel, isSuppressedClick };
}

function mergeSubsequence(full: string[], sub: string[]): string[] {
  const set = new Set(sub);
  let i = 0;
  return full.map((id) => (set.has(id) ? sub[i++] : id));
}
