import { useCallback, useState } from 'react'

export function useOperationsPagination(initialSize = 20) {
  const [{ page, pageSize }, setPagination] = useState({
    page: 1,
    pageSize: initialSize,
  })
  const setPage = useCallback((page: number, pageSize?: number) => {
    setPagination((current) => {
      const size = pageSize ?? current.pageSize
      return current.page === page && current.pageSize === size
        ? current
        : { page, pageSize: size }
    })
  }, [])
  return { page, pageSize, setPage }
}
