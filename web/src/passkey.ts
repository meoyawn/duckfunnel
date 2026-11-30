import { post } from "./api.ts"

type Ceremony<T> = { ceremony: string; options: T }

function refused(error: unknown): never {
  if (error instanceof DOMException && error.name === "NotAllowedError") {
    throw new Error("No passkey was used. Try again when you are ready.", {
      cause: error,
    })
  }
  throw error
}

export async function signIn() {
  const { ceremony, options } = await post<
    Ceremony<PublicKeyCredentialRequestOptionsJSON>
  >("/api/sign-in/start")
  const credential = await navigator.credentials
    .get({ publicKey: PublicKeyCredential.parseRequestOptionsFromJSON(options) })
    .catch(refused)
  await post("/api/sign-in/finish", {
    ceremony,
    credential: (credential as PublicKeyCredential).toJSON(),
  })
}

/** Makes a passkey with a single-use link, which also signs in. */
export async function makePasskey(token: string, name: string) {
  const link = `/api/links/${encodeURIComponent(token)}`
  const { ceremony, options } = await post<
    Ceremony<PublicKeyCredentialCreationOptionsJSON>
  >(`${link}/start`, { name })
  const credential = await navigator.credentials
    .create({
      publicKey: PublicKeyCredential.parseCreationOptionsFromJSON(options),
    })
    .catch(refused)
  await post(`${link}/finish`, {
    ceremony,
    credential: (credential as PublicKeyCredential).toJSON(),
  })
}
