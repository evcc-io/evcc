// Runs requests one after another. Concurrent requests may be applied out of order by the server.
export default () => {
  let last: Promise<unknown> = Promise.resolve();
  return <T>(request: () => Promise<T>): Promise<T> => {
    const result = last.then(request, request);
    last = result;
    return result;
  };
};
