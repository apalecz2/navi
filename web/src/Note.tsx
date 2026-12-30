import Placeholder from '@tiptap/extension-placeholder'
import { TaskItem } from '@tiptap/extension-task-item'
import { TaskList } from '@tiptap/extension-task-list'
import { Markdown } from '@tiptap/markdown'
import { EditorContent, useEditor, useEditorState } from '@tiptap/react'
import StarterKit from '@tiptap/starter-kit'
import { Bold, Heading2, Italic, List, ListChecks, ListOrdered, Quote } from 'lucide-react'
import { useEffect, useRef, useState } from 'react'
import { ApiError, call, refresh, useQuery } from './store'
import type { Note } from './types'
import { Button, Icon } from './ui'

const key = (id: string) => 'navi.draft.' + id

export default function NoteEditor({ id }: { id: string }) {
  const { data, error } = useQuery<Note>(`/notes/${id}`)
  if (!data) return error ? <p className="note">{error}</p> : <div className="skeleton" />
  return <Editor key={id} note={data} />
}

function Editor({ note }: { note: Note }) {
  const base = useRef(note.body)
  const draft = useRef<string | null>(localStorage.getItem(key(note.id)))
  const timer = useRef<ReturnType<typeof setTimeout>>(undefined)
  const busy = useRef(false)
  const [status, setStatus] = useState<'saved' | 'saving' | 'waiting' | 'conflict'>('saved')
  const [theirs, setTheirs] = useState<string | null>(null)

  const save = async () => {
    clearTimeout(timer.current)
    const body = draft.current
    if (body === null || busy.current) return
    busy.current = true
    setStatus('saving')
    try {
      await call('PUT', `/notes/${note.id}`, { body, base: base.current })
      base.current = body
      if (draft.current === body) { draft.current = null; localStorage.removeItem(key(note.id)); setStatus('saved') }
      void refresh()
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        setTheirs((await call<Note>('GET', `/notes/${note.id}`)).body)
        setStatus('conflict')
      } else { setStatus('waiting'); timer.current = setTimeout(save, 8000) }
    } finally {
      busy.current = false
      if (draft.current !== null && draft.current !== body) timer.current = setTimeout(save, 400)
    }
  }
  const saveRef = useRef(save)
  saveRef.current = save

  const editor = useEditor({
    extensions: [StarterKit.configure({ link: { openOnClick: false, autolink: true, defaultProtocol: 'https' } }), TaskList, TaskItem.configure({ nested: true }), Markdown, Placeholder.configure({ placeholder: 'Write here. # for a heading, - for a list, [] for a checkbox.' })],
    content: draft.current ?? note.body, contentType: 'markdown',
    editorProps: { attributes: { 'aria-label': 'Note text', class: 'prose' }, handleClick: (_v, _p, e) => { const a = (e.target as Element).closest('a'); if (a && (e.metaKey || e.ctrlKey)) { open(a.href, '_blank', 'noopener'); return true } return false } },
    onUpdate: ({ editor }) => {
      draft.current = editor.getMarkdown().trimEnd()
      localStorage.setItem(key(note.id), draft.current)
      setStatus((s) => (s === 'conflict' ? s : 'saving'))
      clearTimeout(timer.current)
      timer.current = setTimeout(() => saveRef.current(), 700)
    },
  })
  useEffect(() => { if (draft.current !== null) void saveRef.current(); return () => void saveRef.current() }, [])
  // Changed elsewhere while nothing is being typed here: show it.
  useEffect(() => {
    if (editor && draft.current === null && note.body !== base.current) { base.current = note.body; editor.commands.setContent(note.body, { contentType: 'markdown', emitUpdate: false }) }
  }, [note.body, editor])
  const on = useEditorState({ editor, selector: ({ editor: e }) => ({ b: e?.isActive('bold'), i: e?.isActive('italic'), h: e?.isActive('heading'), ul: e?.isActive('bulletList'), ol: e?.isActive('orderedList'), t: e?.isActive('taskList'), q: e?.isActive('blockquote') }) })
  if (!editor) return null
  const c = () => editor.chain().focus()
  return (
    <div className="noted">
      {status === 'conflict' && theirs !== null && <div className="note" role="alert"><p>This note was changed somewhere else while you were writing.</p>
        <Button tip="Save your version over the other one" small onClick={() => { base.current = theirs; setStatus('saving'); void save() }}>Keep mine</Button> <Button tip="Drop your version and use the other one" small onClick={() => { base.current = theirs; draft.current = null; localStorage.removeItem(key(note.id)); editor.commands.setContent(theirs, { contentType: 'markdown', emitUpdate: false }); setStatus('saved') }}>Take theirs</Button> <Button tip="Put both versions in the note, one after the other" small onClick={() => { const both = `${theirs}\n\n---\n\n${draft.current}`; base.current = theirs; draft.current = both; editor.commands.setContent(both, { contentType: 'markdown', emitUpdate: false }); setStatus('saving'); void save() }}>Keep both</Button></div>}
      <div className="tools" role="toolbar" aria-label="Formatting">
        <Icon label="Heading" aria-pressed={on?.h} onClick={() => c().toggleHeading({ level: 2 }).run()}><Heading2 size={16} /></Icon>
        <Icon label="Bold" aria-pressed={on?.b} onClick={() => c().toggleBold().run()}><Bold size={16} /></Icon>
        <Icon label="Italic" aria-pressed={on?.i} onClick={() => c().toggleItalic().run()}><Italic size={16} /></Icon>
        <Icon label="List" aria-pressed={on?.ul} onClick={() => c().toggleBulletList().run()}><List size={16} /></Icon>
        <Icon label="Numbered list" aria-pressed={on?.ol} onClick={() => c().toggleOrderedList().run()}><ListOrdered size={16} /></Icon>
        <Icon label="Checklist" aria-pressed={on?.t} onClick={() => c().toggleTaskList().run()}><ListChecks size={16} /></Icon>
        <Icon label="Quote" aria-pressed={on?.q} onClick={() => c().toggleBlockquote().run()}><Quote size={16} /></Icon>
        <small role="status">{{ saved: 'Saved', saving: 'Saving…', waiting: 'Kept here, will save when back online', conflict: 'Not saved' }[status]}</small>
      </div>
      <EditorContent editor={editor} />
    </div>
  )
}
