import Panel from "../../components/Panel";
import Page from "../../components/Page";
import React, {useCallback, useEffect, useState} from "react";
import user from "../../../api/resources/user";
import CreateUserForm from "./components/CreateUserForm";
import ChangePasswordForm from "./components/ChangePasswordForm"
import {faTrashAlt} from "@fortawesome/free-solid-svg-icons";
import {FontAwesomeIcon} from "@fortawesome/react-fontawesome";

const UserManagement = () => {

    const [users, setUsers] = useState([]);

    const updateList = useCallback(async () => {
        const res = await user.list();
        if (res) {
            setUsers(res);
        }
    }, []);

    const deleteUser = useCallback(async (username) => {
        user.delete(username)
            .then(updateList);
    }, []);

    useEffect(() => {
        updateList()
    }, []);

    return (
        <Page title="Users" description="Accounts that may use the manager.">
            <Panel
                title="List of Users"
                content={
                    <table className="w-full">
                        <thead>
                        <tr>
                            <th className="table-head">Name</th>
                            <th className="table-head">Role</th>
                            <th className="table-head">Email</th>
                            <th className="table-head">Actions</th>
                        </tr>
                        </thead>
                        <tbody>
                        {users.map(user =>
                            <tr className="py-1" key={user.username}>
                                <td className="table-cell">{user.username}</td>
                                <td className="table-cell">{user.role}</td>
                                <td className="table-cell">{user.email}</td>
                                <td className="table-cell">
                                    <FontAwesomeIcon className="text-red cursor-pointer hover:text-red-light mr-2" onClick={() => deleteUser(user.username)} icon={faTrashAlt}/>
                                </td>
                            </tr>
                        )}
                        </tbody>
                    </table>
                }
                className="mb-4"
            />
            <Panel
                title="Change Password"
                content={<ChangePasswordForm/>}
                className="mb-4"
            />
            <Panel
                title="Create User"
                content={<CreateUserForm updateUserList={updateList}/>}
                className="mb-4"
            />
        </Page>
    )
}

export default UserManagement;