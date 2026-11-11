import client from "../client";
import uploadFiles from "../upload";

const mods = {
    installed: async () => {
        const response = await client.get('/api/mods/list');
        return response.data;
    },
    toggle: async name => {
        const response = await client.post('/api/mods/toggle', {name});
        return response.data;
    },
    delete: async name => {
        const response = await client.post('/api/mods/delete', {name});
        return response.data;
    },
    update: async ({modName, downloadUrl, fileName}) => {
        const response = await client.post('/api/mods/update', {modName, downloadUrl, fileName})
        return response.data;
    },
    upload: async (files, onProgress) => uploadFiles(files, {
        url: '/api/mods/upload',
        field: 'mod_file',
        onProgress
    }),
    deleteAll: async () => {
        const response = await client.post('/api/mods/delete/all');
        return response.data;
    },
    downloadAllURL: '/api/mods/download',
    portal: {
        installMultiple: async mods => {
            const response = await client.post('/api/mods/portal/install/multiple', mods);
            return response.data
        },
        install: async (downloadUrl, fileName, modName) => {
            const response = await client.post('/api/mods/portal/install', {
                downloadUrl,
                fileName,
                modName
            });
            return response.data
        },
        list: async () => {
            const response = await client.get('/api/mods/portal/list');
            return response.data
        },
        info: async mod => {
            const response = await client.get(`/api/mods/portal/info/${mod}`);
            return response.data;
        }
    }
}

export default mods;