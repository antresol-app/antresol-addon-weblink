// Whether the signed-in profile may use the addon (adults without an age
// limit, and admins): the server says, asked once per profile.
import { useEvents, useUser } from '@antresol/addon-sdk'
import { useEffect, useState } from 'react'
import { EVENTS, getMe, refused } from './api'

const asked = new Map<number, Promise<boolean>>()

function ask(userId: number): Promise<boolean> {
  let answer = asked.get(userId)
  if (!answer) {
    answer = getMe().then(
      (me) => me.allowed === true,
      (e: unknown) => {
        // only a refusal is an answer to remember: anything else is asked again
        if (!refused(e)) asked.delete(userId)
        return false
      },
    )
    asked.set(userId, answer)
  }
  return answer
}

/**
 * null: not known yet. Any failure is false; one that was no refusal is asked
 * again on the addon's next event (the badge stays mounted all session).
 */
export function useAllowed(): boolean | null {
  const id = useUser()?.id
  const [answer, setAnswer] = useState<{ id: number; allowed: boolean }>()
  const [again, setAgain] = useState(0)
  useEvents(() => {
    if (id !== undefined && !asked.has(id)) setAgain((n) => n + 1)
  }, EVENTS)
  useEffect(() => {
    if (id === undefined) return
    let current = true
    void ask(id).then((allowed) => current && setAnswer({ id, allowed }))
    return () => void (current = false)
  }, [id, again])
  return answer && answer.id === id ? answer.allowed : null
}
