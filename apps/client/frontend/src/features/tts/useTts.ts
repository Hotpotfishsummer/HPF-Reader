import { getCurrentScope, onScopeDispose, ref, shallowRef } from 'vue'

export type TtsStatus = 'idle' | 'playing' | 'paused'
export type SleepTimerMode = 'off' | '15' | '30' | '60' | 'chapter'

const VOICE_STORAGE_KEY = 'hpf.tts.voice.v1'

function loadSavedVoice(): string {
  if (typeof localStorage === 'undefined') return ''
  try {
    return localStorage.getItem(VOICE_STORAGE_KEY) ?? ''
  } catch {
    return ''
  }
}

function saveVoice(name: string): void {
  if (typeof localStorage === 'undefined') return
  try {
    if (name) localStorage.setItem(VOICE_STORAGE_KEY, name)
    else localStorage.removeItem(VOICE_STORAGE_KEY)
  } catch {
    // ignore
  }
}

export function useTts() {
  const supported = typeof window !== 'undefined' && 'speechSynthesis' in window
  const status = ref<TtsStatus>('idle')
  const rate = ref(1.0)
  const currentText = ref('')
  const voiceName = ref<string>(loadSavedVoice())
  const availableVoices = shallowRef<SpeechSynthesisVoice[]>([])
  const autoTurnPage = ref(true)
  const sleepMode = ref<SleepTimerMode>('off')
  const sleepRemainingSec = ref<number | null>(null)

  let sleepInterval: ReturnType<typeof setInterval> | null = null
  let manualStop = false

  function clearSleepTimer(): void {
    if (sleepInterval !== null) {
      clearInterval(sleepInterval)
      sleepInterval = null
    }
    sleepRemainingSec.value = null
  }

  function setSleepMode(mode: SleepTimerMode): void {
    clearSleepTimer()
    sleepMode.value = mode
    if (mode === '15' || mode === '30' || mode === '60') {
      sleepRemainingSec.value = Number(mode) * 60
      sleepInterval = setInterval(() => {
        if (sleepRemainingSec.value === null) return
        if (status.value !== 'playing') return
        sleepRemainingSec.value -= 1
        if (sleepRemainingSec.value <= 0) {
          stop()
          sleepMode.value = 'off'
          clearSleepTimer()
        }
      }, 1000)
    }
  }

  function setVoiceName(name: string): void {
    voiceName.value = name
    saveVoice(name)
  }

  function loadVoices(): void {
    if (!supported) return
    const voices = window.speechSynthesis.getVoices()
    if (voices.length > 0) {
      availableVoices.value = voices
    }
  }

  if (supported) {
    loadVoices()
    if (window.speechSynthesis.onvoiceschanged !== undefined) {
      window.speechSynthesis.onvoiceschanged = loadVoices
    }
  }

  function stop(): void {
    manualStop = true
    if (supported) {
      window.speechSynthesis.cancel()
    }
    status.value = 'idle'
    currentText.value = ''
  }

  function pause(): void {
    if (!supported || status.value !== 'playing') return
    window.speechSynthesis.pause()
    status.value = 'paused'
  }

  function resume(): void {
    if (!supported || status.value !== 'paused') return
    window.speechSynthesis.resume()
    status.value = 'playing'
  }

  function speak(
    text: string,
    lang = 'zh-CN',
    onEnd?: () => void,
  ): void {
    if (!supported || !text.trim()) return
    stop()
    manualStop = false

    const utterance = new SpeechSynthesisUtterance(text.trim())
    utterance.rate = rate.value
    utterance.lang = lang

    if (voiceName.value) {
      const match = availableVoices.value.find((v) => v.name === voiceName.value)
      if (match) utterance.voice = match
    } else {
      const langMatch = availableVoices.value.find((v) => v.lang.startsWith(lang.slice(0, 2)))
      if (langMatch) utterance.voice = langMatch
    }

    utterance.onstart = () => {
      status.value = 'playing'
      currentText.value = text
    }

    utterance.onend = () => {
      const wasManual = manualStop
      status.value = 'idle'
      currentText.value = ''
      if (!wasManual) {
        onEnd?.()
      }
    }

    utterance.onerror = (e) => {
      console.warn('[tts] utterance error', e)
      status.value = 'idle'
      currentText.value = ''
    }

    window.speechSynthesis.speak(utterance)
  }

  if (getCurrentScope()) {
    onScopeDispose(() => {
      clearSleepTimer()
      stop()
    })
  }

  return {
    supported,
    status,
    rate,
    voiceName,
    availableVoices,
    currentText,
    autoTurnPage,
    sleepMode,
    sleepRemainingSec,
    setVoiceName,
    setSleepMode,
    clearSleepTimer,
    speak,
    pause,
    resume,
    stop,
  }
}
