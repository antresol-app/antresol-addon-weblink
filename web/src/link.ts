/** A loose pre-filter: a text that may hold a video link. The server decides. */
export const looksLikeLink = (text: string) => /(youtu\.be\/|youtube\.com\/)/i.test(text)
