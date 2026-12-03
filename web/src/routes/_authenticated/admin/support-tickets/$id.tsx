import { createFileRoute, notFound } from '@tanstack/react-router'

import { TicketDetail } from '@/features/support-tickets/ticket-detail'
import { useAuthStore } from '@/stores/auth-store'

export const Route = createFileRoute(
  '/_authenticated/admin/support-tickets/$id'
)({
  staticData: { preserveParentTransition: true },
  beforeLoad: ({ params }) => {
    const id = Number(params.id)
    if (!/^[1-9]\d*$/.test(params.id) || !Number.isSafeInteger(id)) {
      throw notFound()
    }
  },
  component: TicketDetailRoute,
})

function TicketDetailRoute() {
  const { id } = Route.useParams()
  const search = Route.useSearch()
  const navigate = Route.useNavigate()
  const userId = useAuthStore((state) => state.auth.user?.id)
  return (
    <TicketDetail
      key={`${userId}:${id}`}
      view='admin'
      id={Number(id)}
      onClose={() =>
        void navigate({
          to: '/admin/support-tickets',
          search,
          replace: true,
          resetScroll: false,
        })
      }
    />
  )
}
