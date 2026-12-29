// Native retirement runs in Exact. The Web build supplies its compositor
// observer at this module boundary. A negative ticket means unobserved.
export async function paintedVisit(visit:number):Promise<number>{
  return -1
}
