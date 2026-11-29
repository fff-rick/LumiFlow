export type PendingGift = {
  userID: number
  roomID: number
  giftID: number
  count: number
  requestID: string
}

export type GiftOrder = {
  order_no: string
  request_id: string
  user_id: number
  room_id: number
  gift_id: number
  gift_name: string
  gift_count: number
  status: string
}

type Storage = Pick<globalThis.Storage, "getItem" | "setItem" | "removeItem">
type GiftResult =
  | { state: "confirmed"; order: GiftOrder; message: string }
  | { state: "pending" | "rejected" | "changed"; message: string }

const storageMessage =
  "无法读取或保存送礼记录，请恢复浏览器存储后再试。已有请求可能已扣款，请勿清除记录后重新送礼。"

function positiveID(value: number) {
  if (!Number.isSafeInteger(value) || value <= 0) {
    throw new Error("送礼参数无效")
  }
}

export function giftStorageKey(userID: number, roomID: number) {
  positiveID(userID)
  positiveID(roomID)
  return `lumiflow_pending_gift_v1:${userID}:${roomID}`
}

export function readPendingGift(
  storage: Storage,
  userID: number,
  roomID: number
): PendingGift | null {
  const key = giftStorageKey(userID, roomID)
  try {
    const raw = storage.getItem(key)
    if (raw === null) return null
    const value: PendingGift = JSON.parse(raw)
    positiveID(value.giftID)
    positiveID(value.count)
    if (
      value.userID !== userID ||
      value.roomID !== roomID ||
      typeof value.requestID !== "string" ||
      !/^[\w:.-]{8,128}$/.test(value.requestID)
    ) {
      throw new Error("invalid pending gift")
    }
    return value
  } catch {
    // A corrupt record may describe a committed order; never replace it with a new key.
    throw new Error(storageMessage)
  }
}

function clearPendingGift(storage: Storage, pending: PendingGift) {
  try {
    const current = readPendingGift(storage, pending.userID, pending.roomID)
    if (current?.requestID === pending.requestID) {
      storage.removeItem(giftStorageKey(pending.userID, pending.roomID))
    }
    return true
  } catch {
    return false
  }
}

// Only explicit business rejections of a first attempt allow a new intent.
// A retry may follow an earlier commit, so even a later 4xx must retain its key.
function firstAttemptRejected(status: number, code: unknown) {
  const codes: Record<string, number> = {
    BAD_REQUEST: 400,
    INVALID_GIFT_COUNT: 400,
    INVALID_IDEMPOTENCY_KEY: 400,
    GIFT_NOT_FOUND: 404,
    GIFT_OFFLINE: 409,
    INSUFFICIENT_BALANCE: 409,
    ROOM_NOT_FOUND: 404,
    ROOM_NOT_LIVING: 409,
    ROOM_BANNED: 403,
  }
  return typeof code === "string" && codes[code] === status
}

export async function submitGift({
  storage,
  locks,
  userID,
  roomID,
  giftID,
  requestID,
  fetcher = fetch,
  idFactory = () => crypto.randomUUID(),
}: {
  storage: Storage
  locks: Pick<LockManager, "request"> | undefined
  userID: number
  roomID: number
  giftID?: number
  requestID?: string
  fetcher?: typeof fetch
  idFactory?: () => string
}): Promise<GiftResult> {
  const key = giftStorageKey(userID, roomID)
  if (!locks)
    throw new Error("当前浏览器暂不支持安全送礼，请更新浏览器后再试。")
  return locks.request(key, async () => {
    let pending = readPendingGift(storage, userID, roomID)
    const firstAttempt = pending === null
    if (requestID && pending?.requestID !== requestID) {
      return {
        state: "changed",
        message: "待确认请求已在其他标签页处理或更新，请查看余额和最新记录。",
      }
    }
    if (!requestID && pending) {
      return {
        state: "pending",
        message: "请先重试确认上一笔礼物，再赠送新的礼物。",
      }
    }
    if (!pending) {
      if (giftID === undefined) throw new Error("没有可重试的送礼请求")
      positiveID(giftID)
      pending = { userID, roomID, giftID, count: 1, requestID: idFactory() }
      try {
        storage.setItem(key, JSON.stringify(pending))
        if (storage.getItem(key) !== JSON.stringify(pending))
          throw new Error("storage write lost")
      } catch {
        throw new Error(storageMessage)
      }
    }

    let response: Response
    let data
    try {
      response = await fetcher(`/api/platform/v1/rooms/${roomID}/gifts`, {
        method: "POST",
        headers: {
          "content-type": "application/json",
          "Idempotency-Key": pending.requestID,
        },
        body: JSON.stringify({
          gift_id: pending.giftID,
          count: pending.count,
          expected_user_id: userID,
        }),
        signal: AbortSignal.timeout(15000),
      })
      data = await response.json()
    } catch {
      return {
        state: "pending",
        message:
          "送礼结果尚未确认，请重试确认。刷新后仍可继续确认，请勿重新下单。",
      }
    }
    if (!response.ok) {
      const reason =
        typeof data?.message === "string"
          ? data.message
          : "平台暂时无法确认送礼结果"
      if (firstAttempt && firstAttemptRejected(response.status, data?.code)) {
        const cleared = clearPendingGift(storage, pending)
        return {
          state: cleared ? "rejected" : "pending",
          message: cleared
            ? reason
            : `${reason}；本地记录未清除，请恢复存储后重试确认。`,
        }
      }
      if (data?.code === "IDEMPOTENCY_CONFLICT") {
        return {
          state: "pending",
          message: "送礼请求与原订单参数冲突，记录已保留。请核对订单或联系支持后再处理。",
        }
      }
      if (data?.code === "GIFT_USER_CHANGED") {
        return {
          state: "pending",
          message: "登录账号已变化，请切回原账号后重试确认，原请求已保留。",
        }
      }
      return {
        state: "pending",
        message: `${reason}；原请求已保留，请重试确认。账号变化时请先切回原账号。`,
      }
    }
    const order: GiftOrder | undefined = data?.order
    if (
      !order ||
      typeof order.order_no !== "string" ||
      !order.order_no ||
      typeof order.gift_name !== "string" ||
      order.request_id !== pending.requestID ||
      order.user_id !== userID ||
      order.room_id !== roomID ||
      order.gift_id !== pending.giftID ||
      order.gift_count !== pending.count ||
      order.status !== "SUCCESS"
    ) {
      return {
        state: "pending",
        message: "平台返回的订单无法确认，原请求已保留，请重试确认。",
      }
    }
    const cleared = clearPendingGift(storage, pending)
    return {
      state: "confirmed",
      order,
      message: cleared
        ? `已确认送出 ${order.gift_name}。`
        : "送礼已成功，但本地记录未清除，请恢复存储后重试确认；重复确认不会再次扣款。",
    }
  })
}
