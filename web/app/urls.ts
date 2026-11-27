export const sessionURL = (id: string) => '/sessions/' + (id === '.' || id === '..' ? '~' : '') + encodeURIComponent(id);
export const repositoryURL = (id: string) => '/repositories/' + id.split('/').map(encodeURIComponent).join('/');
export const treeURL = (repo: string, tree: string) => repositoryURL(repo) + '/worktrees/' + encodeURIComponent(tree);
