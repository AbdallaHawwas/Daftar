import { useEffect, useRef, useState } from 'react';
import { BrowserMultiFormatReader, type IScannerControls } from '@zxing/browser';
import { Camera, Search } from 'lucide-react';
import { api, ScanGate, type Row } from './api';
import { Field, Modal } from './ui';

export function Scanner({ onClose, onResult }: { onClose: () => void; onResult: (row: Row) => void }) {
  const [code, setCode] = useState('');
  const [error, setError] = useState('');
  const [camera, setCamera] = useState(false);
  const [busy, setBusy] = useState(false);
  const video = useRef<HTMLVideoElement>(null);
  const controls = useRef<IScannerControls | null>(null);
  const gate = useRef(new ScanGate());
  const lookup = useRef<AbortController | null>(null);
  const result = useRef(onResult);
  result.current = onResult;

  useEffect(() => () => {
    lookup.current?.abort();
    lookup.current = null;
    controls.current?.stop();
  }, []);

  async function resolve(input: string, fromCamera = false) {
    const value = input.trim();
    if (!value || value.length > 150 || lookup.current || (fromCamera && !gate.current.accept(value))) return;
    const request = new AbortController();
    lookup.current = request;
    setBusy(true);
    setError('');
    try {
      const rows: Row[] = await api('scan?code=' + encodeURIComponent(value), { signal: request.signal });
      if (!rows.length) throw new Error('الكود غير معروف في هذه الشركة');
      if (rows.length > 1) throw new Error('الباركود مرتبط بأكثر من منتج. استخدم كود المنتج.');
      if (!request.signal.aborted) {
        controls.current?.stop();
        result.current(rows[0]);
      }
    } catch (e) {
      if (!request.signal.aborted) setError((e as Error).message);
    } finally {
      if (lookup.current === request) {
        lookup.current = null;
        setBusy(false);
      }
    }
  }

  useEffect(() => {
    if (!camera || !video.current) return;
    const reader = new BrowserMultiFormatReader();
    let stopped = false;
    reader.decodeFromVideoDevice(undefined, video.current, (reading) => {
      if (!stopped && reading) void resolve(reading.getText(), true);
    }).then((state) => {
      if (stopped) state.stop();
      else controls.current = state;
    }).catch(() => {
      if (stopped) return;
      setError('تعذر فتح الكاميرا. اسمح باستخدامها أو أدخل الكود يدويًا.');
      setCamera(false);
    });
    return () => {
      stopped = true;
      controls.current?.stop();
      controls.current = null;
    };
  }, [camera]);

  return <Modal title="مسح QR أو باركود" onClose={onClose}>
    <p>وجّه الكاميرا إلى باركود المنتج أو رمز QR. تقدر كمان تستخدم قارئ USB أو تكتب الكود يدويًا.</p>
    {camera ? <><div className="camera"><video ref={video} muted playsInline/><span/></div>
      <button type="button" className="secondary" onClick={() => setCamera(false)}>إيقاف الكاميرا</button></>
      : <button type="button" className="camera-start" onClick={() => setCamera(true)}><Camera size={32}/><strong>تشغيل الكاميرا</strong><small>لن يتم حفظ صور أو تسجيل فيديو</small></button>}
    <form onSubmit={(e) => { e.preventDefault(); void resolve(code); }}>
      <Field label="الكود / إدخال يدوي"><input autoFocus value={code} onChange={(e) => setCode(e.target.value)} required maxLength={150} dir="ltr" placeholder="SKU أو DAFTAR:…"/></Field>
      {error && <p className="alert error" role="alert">{error}</p>}
      <div className="modal-footer"><button disabled={busy} className="primary"><Search size={17}/>بحث عن المنتج</button></div>
    </form>
  </Modal>;
}
