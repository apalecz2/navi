export type ObjType = 'area' | 'project' | 'habit' | 'task' | 'goal' | 'note' | 'tracker' | 'text' | 'shape' | 'view' | 'shortcut'

export type Obj = {
  id: string; type: ObjType; parent_id: string | null; target_id?: string | null; title: string
  x: number; y: number; w: number; h: number; z: number; color: string | null; props: Record<string, any> | null
  created_at: string; updated_at: string
}
export type Link = { id: string; from_id: string; to_id: string; relation: 'relates_to' | 'supports' | 'blocks' }
export type Step = {
  id: string; item_id?: string; position?: number; title: string; kind: 'check' | 'strength' | 'timed'
  sets: number; reps: number | null; weight_kg: number | null; seconds: number | null; note: string
}
export type Attrs = { assume?: 'done' | 'missed'; nag?: 'off' | 'gentle' | 'firm'; auto_minutes?: number; tiny?: string; why?: string }
export type Schedule = {
  kind: 'one_off' | 'fixed' | 'windowed' | 'fuzzy'; rrule?: string; at?: string; period?: 'day' | 'week' | 'month'
  count?: number; days_allowed?: string[]; window?: string[]; min_gap_hours?: number
}
export type Habit = {
  id: string; title: string; schedule: Schedule; schedule_text: string; notify: boolean; notes: string; paused_until: string | null
  attrs: Attrs; steps: Step[]
  stats: { streak: number; best: number; streak_unit: string; rate30: number; week_done: number; week_target: number; total: number; miss_run: number }
}
export type DayStatus = 'completed' | 'skipped' | 'missed' | 'open'
export type HabitDay = { occurrence_id: string; item_id: string; starts_at: string; status: DayStatus; date: string }
export type Goal = {
  id: string; title: string; metric: 'completions' | 'minutes' | 'tasks' | 'percent'; scope_id: string | null; target: number; done: number
  percent: number; period_kind: string; period_start: string; period_end: string; repeats: boolean; status: string
  pace: 'met' | 'ahead' | 'on' | 'behind'; note: string
}
export type TaskStatus = 'backlog' | 'todo' | 'doing' | 'waiting' | 'done' | 'dropped'
export type Task = {
  id: string; parent_id: string | null; title: string; status: TaskStatus; priority: number; estimate_minutes: number | null
  due_on: string | null; due_time: string | null; focus_on: string | null; notes: string; completed_at: string | null; created_at: string
  repeat: string; series_id: string | null; appears_on: string | null; reminders: string[]
}
export type NoteBrief = { id: string; excerpt: string; journal_on: string | null; updated_at: string }
export type Note = { id: string; title: string; body: string; journal_on: string | null; updated_at: string }
export type TrackerLog = { tracker_id: string; on_date: string; value: number; note: string }
export type Tracker = { id: string; title: string; unit: string; target: number | null; direction: 'up' | 'down'; logs?: TrackerLog[] }
export type Category = { id: string; name: string; color: string; counts_as: 'productive' | 'neutral' | 'wasted'; position: number; archived: boolean }
export type Calendar = { id: string; name: string; color: string; href: string | null; writable: boolean; visible: boolean }
export type Conflict = { id: string; event_id: string; title: string; field: string; kept: string; discarded: string; at: string }
export type TimeEntry = {
  id: string; object_id: string | null; category_id: string | null; started_at: string; ended_at: string | null; note: string; title: string | null
  parts: { object_id: string | null; category_id: string | null; share: number; title?: string | null }[]; event_id: string | null; event_start: string | null
}
export type Settings = {
  morning_at: string; evening_at: string; quiet_from: string; quiet_to: string; day_start_hour: number; week_start: number
  max_nudges: number; morning_plan: boolean; evening: boolean; weekly_review: boolean; time_checkins: boolean; checkin_hours: number
  comebacks: boolean; offer_time: boolean; units: 'kg' | 'lb'; waking_minutes: number; onboarded: boolean; tz: string
}
export type State = {
  rev: number; today: string; now: string; tz: string; settings: Settings; objects: Obj[]; links: Link[]; habits: Habit[]; goals: Goal[]
  tasks: Task[]; notes: NoteBrief[]; trackers: Tracker[]; categories: Category[]; calendars: Calendar[]; conflicts: Conflict[]
  timer: TimeEntry | null; paused_until: string | null
}
export type Instance = {
  event_id: string; calendar_id: string; title: string; starts_at: string; ends_at: string; all_day: boolean; date?: string; end_date?: string
  location: string; notes: string; repeats: boolean; original_start: string; read_only: boolean; task_id: string | null; reminders: string[]; rrule: string
  done: { id: string; type: ObjType; title: string }[]
}
export type StepLog = { occurrence_id: string; step_id: string; set_no: number; reps: number | null; weight_kg: number | null; seconds: number | null; at: string }
export type Range = {
  from: string; to: string; habit_days: HabitDay[]; events: Instance[]; time: TimeEntry[]; step_logs: StepLog[]; tracker_logs: TrackerLog[]
}
export type Review = {
  from: string; to: string
  habits: { id: string; title: string; done: number; of: number; prev_done: number; prev_of: number }[]
  time: { category_id: string; name: string; color: string; counts_as: string; minutes: number; previous: number }[]
  tasks_done: Task[]; goals: Goal[]; insights: string[]
}
export type Hit = { id: string; type: ObjType; title: string; path: string; text?: string }
export type HistoryRow = { seq: number; kind: string; source: string; at: string; before: any; after: any; undone: boolean }
